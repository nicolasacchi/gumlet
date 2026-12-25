package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestGet_AuthHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer test-key" {
			t.Errorf("got auth %q, want %q", auth, "Bearer test-key")
		}
		w.Write([]byte(`{"ok": true}`))
	}))
	defer srv.Close()

	c := New("test-key", srv.URL, false)
	_, err := c.Get(context.Background(), "/test", nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestGet_AcceptHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept := r.Header.Get("Accept")
		if accept != "application/json" {
			t.Errorf("got accept %q, want %q", accept, "application/json")
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := New("key", srv.URL, false)
	c.Get(context.Background(), "/test", nil)
}

func TestPost_ContentType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ct := r.Header.Get("Content-Type")
		if ct != "application/json" {
			t.Errorf("got content-type %q, want %q", ct, "application/json")
		}
		w.Write([]byte(`{"created": true}`))
	}))
	defer srv.Close()

	c := New("key", srv.URL, false)
	c.Post(context.Background(), "/test", map[string]string{"name": "test"})
}

func TestGet_404(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		w.Write([]byte(`{"message": "not found"}`))
	}))
	defer srv.Close()

	c := New("key", srv.URL, false)
	_, err := c.Get(context.Background(), "/missing", nil)
	if err == nil {
		t.Fatal("expected error for 404")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if apiErr.StatusCode != 404 {
		t.Errorf("got status %d, want 404", apiErr.StatusCode)
	}
}

func TestGet_401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error": "unauthorized"}`))
	}))
	defer srv.Close()

	c := New("bad-key", srv.URL, false)
	_, err := c.Get(context.Background(), "/test", nil)
	if err == nil {
		t.Fatal("expected error for 401")
	}
	apiErr := err.(*APIError)
	if apiErr.ExitCode() != 2 {
		t.Errorf("got exit code %d, want 2 (canonical auth)", apiErr.ExitCode())
	}
}

func TestExitCodeValidationStatuses(t *testing.T) {
	for _, status := range []int{400, 409, 422} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message": "invalid"}`))
		}))
		c := New("k", srv.URL, false)
		_, err := c.Get(context.Background(), "/test", nil)
		srv.Close()
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("status %d: expected APIError, got %v", status, err)
		}
		if apiErr.ExitCode() != 3 {
			t.Errorf("status %d: got exit code %d, want 3 (validation)", status, apiErr.ExitCode())
		}
	}
}

func TestDeleteNoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("got method %s, want DELETE", r.Method)
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()

	c := New("key", srv.URL, false)
	err := c.Delete(context.Background(), "/resource/123")
	if err != nil {
		t.Fatal(err)
	}
}

func TestBuildURL(t *testing.T) {
	c := New("key", "https://api.gumlet.com", false)

	tests := []struct {
		path string
		want string
	}{
		{"v1/image/source", "https://api.gumlet.com/v1/image/source"},
		{"/v1/image/source", "https://api.gumlet.com/v1/image/source"},
		{"https://other.com/path", "https://other.com/path"},
	}
	for _, tt := range tests {
		got := c.buildURL(tt.path, nil)
		if got != tt.want {
			t.Errorf("buildURL(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

func TestRetryDelay(t *testing.T) {
	// With Retry-After header
	d := retryDelay(0, "5")
	if d != 5e9 {
		t.Errorf("got %v, want 5s", d)
	}

	// Without Retry-After, first attempt should be ~1s
	d = retryDelay(0, "")
	if d < 1e9 || d > 1500000000 {
		t.Errorf("got %v, want ~1s", d)
	}
}

func TestHumanBytes(t *testing.T) {
	tests := []struct {
		input int
		want  string
	}{
		{500, "500B"},
		{1024, "1.0KB"},
		{1536, "1.5KB"},
		{1048576, "1.0MB"},
	}
	for _, tt := range tests {
		got := humanBytes(tt.input)
		if got != tt.want {
			t.Errorf("humanBytes(%d) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestDryRun_BlocksWritesAllowsReads(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := New("k", srv.URL, false)
	c.SetDryRun(true)
	ctx := context.Background()

	var dre *DryRunError
	if _, err := c.Post(ctx, "/x", map[string]string{"a": "b"}); !errors.As(err, &dre) {
		t.Fatalf("Post: want DryRunError, got %v", err)
	}
	if err := c.Delete(ctx, "/x"); !errors.As(err, &dre) {
		t.Fatalf("Delete: want DryRunError, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("writes reached server: %d", hits.Load())
	}
	if _, err := c.Get(ctx, "/x", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PostRead(ctx, "/q", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("reads: got %d hits, want 2", hits.Load())
	}
}

func fastClient(url string) *Client {
	c := New("k", url, false)
	c.maxRetries = 2
	return c
}

func TestRetry_PostNotRetriedOn5xx(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(502)
	}))
	defer srv.Close()
	if _, err := fastClient(srv.URL).Post(context.Background(), "/x", map[string]string{}); err == nil {
		t.Fatal("want error")
	}
	if hits.Load() != 1 {
		t.Fatalf("POST 502 sent %d times, want 1", hits.Load())
	}
}

func TestRetry_PostNotRetriedOnNetworkError(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close()
	}))
	defer srv.Close()
	if _, err := fastClient(srv.URL).Post(context.Background(), "/x", map[string]string{}); err == nil {
		t.Fatal("want error")
	}
	if hits.Load() != 1 {
		t.Fatalf("POST network error sent %d times, want 1", hits.Load())
	}
}

func TestRetry_PostReadRetriedOn5xx(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if hits.Load() == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	if _, err := fastClient(srv.URL).PostRead(context.Background(), "/q", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("got %d hits, want 2", hits.Load())
	}
}

func TestRetry_429RetriedForPost(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if hits.Load() == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	if _, err := fastClient(srv.URL).Post(context.Background(), "/x", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("got %d hits, want 2", hits.Load())
	}
}

func TestRetryDelay_RetryAfterCapped(t *testing.T) {
	if d := retryDelay(0, "3600"); d != MaxRetryAfter {
		t.Fatalf("got %s, want %s", d, MaxRetryAfter)
	}
}

// The message of the API must reach the user, whatever the shape of the error.
func TestParseError_Body(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"object", 400, `{"error":{"code":"invalid_date_range","message":"too long"}}`, "400: too long (invalid_date_range)"},
		{"object without a code", 404, `{"error":{"message":"no such source"}}`, "404: no such source"},
		{"object with a code only", 400, `{"error":{"code":"bad_id"}}`, "400: bad_id"},
		{"object with a number as code", 400, `{"error":{"code":1002,"message":"bad id"}}`, "400: bad id (1002)"},
		{"object with nothing known", 400, `{"error":{"x":1}}`, "400: Bad Request"},
		{"string", 400, `{"error":"bad id"}`, "400: bad id"},
		{"message", 400, `{"message":"bad id"}`, "400: bad id"},
		{"empty", 400, ``, "400: Bad Request"},
		{"not JSON", 404, `<html>`, "404: resource not found"},
		{"401 object", 401, `{"error":{"code":"unauthorized","message":"bad key"}}`, "401: bad key (unauthorized)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			_, err := New("key", srv.URL, false).Get(context.Background(), "/test", nil)
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Error() != tt.want {
				t.Fatalf("err = %v, want %s", err, tt.want)
			}
			if (tt.status == 401) != (apiErr.Hint != "") {
				t.Errorf("hint = %q", apiErr.Hint)
			}
		})
	}
}
