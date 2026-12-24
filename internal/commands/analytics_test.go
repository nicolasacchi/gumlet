package commands

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/spf13/pflag"
)

// toServer sends every request to a local server.
type toServer struct{ host string }

func (s toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "http", s.host
	return http.DefaultTransport.RoundTrip(req)
}

func serveAPI(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(h)
	u, _ := url.Parse(srv.URL)
	client.DefaultTransport = toServer{u.Host}
	t.Cleanup(func() { srv.Close(); client.DefaultTransport = nil })
}

// runWithStdout runs the real command line and returns what it prints on
// stdout and on stderr. Flags are back at their defaults afterwards.
func runWithStdout(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	notes, err := runCLI(t, args...)
	_ = w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	cmd, _, _ := rootCmd.Find(args)
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Changed {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		}
	})
	return string(b), notes, err
}

func TestAnalyticsSourceFilter(t *testing.T) {
	t.Setenv("GUMLET_API_KEY", "k")
	// Like the real API: only filters.source_id selects a source.
	serveAPI(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Filters struct {
				SourceID string `json:"source_id"`
			} `json:"filters"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		units := map[string]string{"": "900", "src1": "7"}[body.Filters.SourceID]
		if units == "" {
			_, _ = io.WriteString(w, `{"requests_count":[]}`)
			return
		}
		_, _ = io.WriteString(w, `{"requests_count":[{"units":`+units+`,"timestamp":1767268800}]}`)
	})

	for _, tc := range []struct {
		name  string
		args  []string
		want  string
		whole bool
	}{
		{"one source", []string{"--source-id", "src1"}, `[{"date":"2026-01-01","requests_count":7}]`, false},
		{"source without data", []string{"--source-id", "src2"}, `[]`, false},
		{"whole account", nil, `[{"date":"2026-01-01","requests_count":900}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, notes, err := runWithStdout(t, append([]string{"analytics", "requests"}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			var v any
			if err := json.Unmarshal([]byte(out), &v); err != nil {
				t.Fatalf("not JSON: %s", out)
			}
			if got, _ := json.Marshal(v); string(got) != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
			if strings.Contains(notes, "whole account") != tc.whole {
				t.Errorf("stderr = %q, whole account = %v", notes, tc.whole)
			}
		})
	}
}

func TestRefusedFlagValuesExit3(t *testing.T) {
	t.Setenv("GUMLET_API_KEY", "k")
	calls := 0
	serveAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = io.WriteString(w, `{}`)
		if calls > 5 { // the endless loop of an unchecked batch size
			panic(http.ErrAbortHandler)
		}
	})
	purge := []string{"cache", "purge", "--url", "https://ns.gumlet.io/a.jpg", "-s", "ns", "--batch-size"}
	for _, args := range [][]string{
		append(append([]string{}, purge...), "0", "--dry-run"),
		append(append([]string{}, purge...), "-5", "--dry-run"),
		append(append([]string{}, purge...), "0"),
		{"analytics", "summary", "--source-id", ""},
	} {
		_, _, err := runWithStdout(t, args...)
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) || apiErr.ExitCode() != 3 {
			t.Errorf("%v: err = %v, want exit 3", args, err)
		}
	}
	if calls != 0 {
		t.Errorf("%d requests were sent", calls)
	}
}
