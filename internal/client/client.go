package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nicolasacchi/clicore/redact"
)

const (
	DefaultBaseURL = "https://api.gumlet.com"
	MaxRetries     = 3
	Timeout        = 30 * time.Second
)

// MaxRetryAfter caps how long a Retry-After header can make us wait.
const MaxRetryAfter = 60 * time.Second

// DefaultTransport, when non-nil, is used by New for every client (tests inject
// a fake transport here so no real network call is made).
var DefaultTransport http.RoundTripper

// DryRunError is returned instead of sending a state-changing request when the
// client is in dry-run mode. Callers print Describe() and exit 0.
type DryRunError struct {
	Method string
	Path   string
	Body   string
}

func (e *DryRunError) Error() string { return "dry-run: " + e.Describe() }

// Describe renders the intended mutation.
func (e *DryRunError) Describe() string {
	s := fmt.Sprintf("--dry-run: would send %s %s", e.Method, e.Path)
	if e.Body != "" {
		s += " " + e.Body
	}
	return s + ", no changes made"
}

type Client struct {
	http       *http.Client
	dryRun     bool
	apiKey     string
	baseURL    string
	verbose    bool
	maxRetries int
}

func New(apiKey, baseURL string, verbose bool) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	hc := &http.Client{Timeout: Timeout}
	if DefaultTransport != nil {
		hc.Transport = DefaultTransport
	}
	return &Client{
		http:       hc,
		apiKey:     apiKey,
		baseURL:    strings.TrimRight(baseURL, "/"),
		verbose:    verbose,
		maxRetries: MaxRetries,
	}
}

// SetDryRun makes every state-changing request return a *DryRunError instead
// of being sent. Reads (including read-only POSTs) are unaffected.
func (c *Client) SetDryRun(v bool) { c.dryRun = v }

// Get performs a GET request and returns the response body as raw JSON.
func (c *Client) Get(ctx context.Context, path string, params url.Values) (json.RawMessage, error) {
	u := c.buildURL(path, params)
	return c.doRequest(ctx, http.MethodGet, u, nil, false)
}

// Post performs a state-changing POST with a JSON body. It is honoured by
// dry-run and is never retried on network errors or 5xx.
func (c *Client) Post(ctx context.Context, path string, body any) (json.RawMessage, error) {
	u := c.buildURL(path, nil)
	return c.doJSON(ctx, http.MethodPost, u, body, false)
}

// PostRead performs a read-only POST (query/aggregate endpoint). It is sent
// under --dry-run and may be retried like a GET.
func (c *Client) PostRead(ctx context.Context, path string, body any) (json.RawMessage, error) {
	u := c.buildURL(path, nil)
	return c.doJSON(ctx, http.MethodPost, u, body, true)
}

// isIdempotent reports whether a request may be retried after a network error
// or a 5xx: idempotent methods and POSTs explicitly marked read-only.
func isIdempotent(method string, readOnly bool) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:
		return true
	}
	return method == http.MethodPost && readOnly
}

// isWrite reports whether a request changes remote state.
func isWrite(method string, readOnly bool) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	case http.MethodPost:
		return !readOnly
	}
	return true
}

// Delete performs a DELETE request.
func (c *Client) Delete(ctx context.Context, path string) error {
	u := c.buildURL(path, nil)
	_, err := c.doRequest(ctx, http.MethodDelete, u, nil, false)
	return err
}

// Head performs a HEAD/GET request to an arbitrary URL (for transform inspect).
// Does not use API auth — inspects public CDN URLs.
func (c *Client) Head(rawURL string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	return c.http.Do(req)
}

func (c *Client) buildURL(path string, params url.Values) string {
	if strings.HasPrefix(path, "http") {
		return path
	}
	u := c.baseURL + "/" + strings.TrimLeft(path, "/")
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	return u
}

func (c *Client) doJSON(ctx context.Context, method, rawURL string, body any, readOnly bool) (json.RawMessage, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return nil, fmt.Errorf("encode request body: %w", err)
	}
	return c.doRequest(ctx, method, rawURL, &buf, readOnly)
}

func (c *Client) doRequest(ctx context.Context, method, rawURL string, body io.Reader, readOnly bool) (json.RawMessage, error) {
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("read request body: %w", err)
		}
	}

	if c.dryRun && isWrite(method, readOnly) {
		return nil, &DryRunError{Method: method, Path: redact.URL(rawURL), Body: strings.TrimSpace(redactBody(bodyBytes))}
	}

	if c.verbose {
		fmt.Fprintf(os.Stderr, "> %s %s\n", method, redact.URL(rawURL))
		if len(bodyBytes) > 0 {
			fmt.Fprintf(os.Stderr, "> Body: %s\n", redactBody(bodyBytes))
		}
	}

	start := time.Now()
	resp, err := c.doWithRetry(ctx, method, rawURL, bodyBytes, isIdempotent(method, readOnly))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	elapsed := time.Since(start)

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if c.verbose {
		fmt.Fprintf(os.Stderr, "< %d %s (%s, %s)\n", resp.StatusCode, http.StatusText(resp.StatusCode), elapsed.Round(time.Millisecond), humanBytes(len(respBody)))
	}

	if resp.StatusCode == http.StatusNoContent {
		return json.RawMessage("{}"), nil
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if c.verbose {
			fmt.Fprintf(os.Stderr, "< Body: %s\n", redactBody(respBody))
		}
		return nil, c.parseError(respBody, resp.StatusCode)
	}

	if len(respBody) == 0 {
		return json.RawMessage("{}"), nil
	}

	return json.RawMessage(respBody), nil
}

// gumletSecret matches the credentials of a source config that the shared redact
// package does not know. The value may hold escaped quotes, as a JSON key does.
var gumletSecret = regexp.MustCompile(`"(access_key|service_account_key|azure_shared_token)"\s*:\s*"(?:[^"\\]|\\.)*"`)

// redactBody masks the secrets and personal data of a body before it is printed.
func redactBody(b []byte) string {
	return redact.Body(gumletSecret.ReplaceAll(b, []byte(`"$1":"`+redact.Marker+`"`)))
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if req.Method == http.MethodPost || req.Method == http.MethodPatch || req.Method == http.MethodPut {
		req.Header.Set("Content-Type", "application/json")
	}
}

func (c *Client) doWithRetry(ctx context.Context, method, rawURL string, bodyBytes []byte, idempotent bool) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		c.setHeaders(req)

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("request failed: %w", err)
			if !idempotent || attempt == c.maxRetries {
				return nil, lastErr
			}
			delay := retryDelay(attempt, "")
			if c.verbose {
				fmt.Fprintf(os.Stderr, "! request error, retrying in %s (attempt %d/%d)\n", delay, attempt+1, c.maxRetries)
			}
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		retryable := resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && idempotent)
		if retryable {
			if attempt == c.maxRetries {
				_ = resp.Body.Close()
				return nil, &APIError{
					StatusCode: resp.StatusCode,
					Title:      http.StatusText(resp.StatusCode),
					Detail:     fmt.Sprintf("failed after %d retries", c.maxRetries),
				}
			}
			_ = resp.Body.Close()
			delay := retryDelay(attempt, resp.Header.Get("Retry-After"))
			if c.verbose {
				fmt.Fprintf(os.Stderr, "! %d %s, retrying in %s (attempt %d/%d)\n",
					resp.StatusCode, http.StatusText(resp.StatusCode), delay, attempt+1, c.maxRetries)
			}
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		return resp, nil
	}
	return nil, lastErr
}

func (c *Client) parseError(body []byte, statusCode int) *APIError {
	apiErr := &APIError{StatusCode: statusCode}

	// Try common JSON error formats
	var errResp map[string]any
	if json.Unmarshal(body, &errResp) == nil {
		if msg, ok := errResp["message"].(string); ok {
			apiErr.Detail = msg
		} else if msg, ok := errResp["error"].(string); ok {
			apiErr.Detail = msg
		} else if obj, ok := errResp["error"].(map[string]any); ok {
			apiErr.Detail = errorObjectText(obj)
		}
	}

	if apiErr.Detail == "" && apiErr.Title == "" {
		switch statusCode {
		case 401:
			apiErr.Detail = "authentication failed — check GUMLET_API_KEY env var or --api-key flag"
		case 403:
			apiErr.Detail = "forbidden — your API key may not have access to this resource"
		case 404:
			apiErr.Detail = "resource not found"
		default:
			apiErr.Detail = http.StatusText(statusCode)
		}
	}

	apiErr.Hint = hintForError(statusCode)
	return apiErr
}

// errorObjectText returns the text of {"error":{"code":"…","message":"…"}}:
// "message (code)", or the one that is there.
func errorObjectText(obj map[string]any) string {
	msg, _ := obj["message"].(string)
	var code string
	switch v := obj["code"].(type) {
	case string:
		code = v
	case float64:
		code = strconv.FormatFloat(v, 'f', -1, 64)
	}
	switch {
	case msg == "":
		return code
	case code == "":
		return msg
	default:
		return msg + " (" + code + ")"
	}
}

func retryDelay(attempt int, retryAfter string) time.Duration {
	if retryAfter != "" {
		if seconds, err := strconv.Atoi(retryAfter); err == nil && seconds > 0 {
			d := time.Duration(seconds) * time.Second
			if d > MaxRetryAfter {
				d = MaxRetryAfter
			}
			return d
		}
	}
	base := time.Duration(math.Pow(2, float64(attempt))) * time.Second
	jitter := time.Duration(rand.IntN(500)) * time.Millisecond
	return base + jitter
}

func humanBytes(b int) string {
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	kb := float64(b) / 1024
	if kb < 1024 {
		return fmt.Sprintf("%.1fKB", kb)
	}
	return fmt.Sprintf("%.1fMB", kb/1024)
}
