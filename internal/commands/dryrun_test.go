package commands

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/spf13/cobra"
)

type recordingTransport struct {
	mu   sync.Mutex
	reqs []string
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Method+" "+req.URL.Path)
	r.mu.Unlock()
	return &http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{}`)),
		Request:    req,
	}, nil
}

// Invocations per leaf command. A leaf missing from both maps fails the test,
// so a new verb must be classified here (write or read) before it ships.
var dryRunWriteCmds = map[string][]string{
	"source create": {"source", "create", "--name", "n", "--type", "web_folder", "--namespace", "ns", "--origin-url", "https://o.example"},
	"source update": {"source", "update", "src1", "--name", "n2"},
	"source delete": {"source", "delete", "src1"},
	"config add":    {"config", "add", "p1", "--api-key", "k12345678"},
	"config remove": {"config", "remove", "p1"},
	"config use":    {"config", "use", "p1"},
	"cache purge":   {"cache", "purge", "--url", "https://ns.gumlet.io/a.jpg", "-s", "ns"},
}

var dryRunReadCmds = map[string][]string{
	"source list":         {"source", "list"},
	"source describe":     {"source", "describe", "src1"},
	"analytics bandwidth": {"analytics", "bandwidth", "--source-id", "s"},
	"analytics requests":  {"analytics", "requests", "--source-id", "s"},
	"analytics summary":   {"analytics", "summary", "--source-id", "s"},
	"transform inspect":   {"transform", "inspect", "https://ns.gumlet.io/a.jpg"},
	"transform url":       {"transform", "url", "https://ns.gumlet.io/a.jpg", "--width", "10"},
	// Local-only read commands.
	"config list":    nil,
	"config current": nil,
	"version":        nil,
}

func leafPaths(cmd *cobra.Command, prefix string, out *[]string) {
	for _, c := range cmd.Commands() {
		name := strings.TrimSpace(prefix + " " + c.Name())
		if c.Name() == "help" || c.Name() == "completion" {
			continue
		}
		if len(c.Commands()) > 0 {
			leafPaths(c, name, out)
			continue
		}
		*out = append(*out, name)
	}
}

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	rootCmd.SetOut(&buf)
	rootCmd.SetErr(&buf)
	rootCmd.SetArgs(args)
	err := rootCmd.Execute()
	err = handleDryRun(&buf, err)
	return buf.String(), err
}

func TestDryRun_NoStateChangingRequestSent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rt := &recordingTransport{}
	client.DefaultTransport = rt
	t.Cleanup(func() { client.DefaultTransport = nil })

	var leaves []string
	leafPaths(rootCmd, "", &leaves)
	for _, leaf := range leaves {
		_, w := dryRunWriteCmds[leaf]
		_, r := dryRunReadCmds[leaf]
		if !w && !r {
			t.Errorf("command %q is not classified in dryrun_test.go (write or read)", leaf)
		}
	}

	for name, args := range dryRunWriteCmds {
		rt.reqs = nil
		full := append([]string{"--api-key", "k", "--dry-run"}, args...)
		out, err := runCLI(t, full...)
		if err != nil {
			t.Errorf("%s: dry-run returned error: %v", name, err)
		}
		if len(rt.reqs) != 0 {
			t.Errorf("%s: sent requests under --dry-run: %v", name, rt.reqs)
		}
		if out == "" && name != "cache purge" { // cache purge JSON preview goes through printData (stdout)
			t.Errorf("%s: dry-run printed nothing", name)
		}
	}
}

func TestDryRun_ReadsStillWork(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rt := &recordingTransport{}
	client.DefaultTransport = rt
	t.Cleanup(func() { client.DefaultTransport = nil })

	for _, name := range []string{"source list", "analytics summary"} {
		rt.reqs = nil
		full := append([]string{"--api-key", "k", "--dry-run", "--json"}, dryRunReadCmds[name]...)
		if _, err := runCLI(t, full...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(rt.reqs) == 0 {
			t.Errorf("%s: read request was not sent under --dry-run", name)
		}
	}
}

func TestDryRun_ConfigWritesDoNotTouchFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Cleanup(func() { dryRunFlag = false })
	for _, args := range [][]string{
		{"config", "add", "p1", "--api-key", "k12345678", "--dry-run"},
		{"config", "use", "p1", "--dry-run"},
		{"config", "remove", "p1", "--dry-run"},
	} {
		if _, err := runCLI(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	var found []string
	filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = append(found, p)
		}
		return nil
	})
	if len(found) != 0 {
		t.Fatalf("dry-run wrote files: %v", found)
	}
}

func TestSourceUpdate_RequiresConfirm(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rt := &recordingTransport{}
	client.DefaultTransport = rt
	t.Cleanup(func() { client.DefaultTransport = nil; yesFlag = false; dryRunFlag = false })

	_, err := runCLI(t, "--api-key", "k", "--yes=false", "--dry-run=false", "source", "update", "src1", "--name", "n2")
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.ExitCode() != 6 {
		t.Fatalf("expected write_locked (exit 6) without --yes, got %v", err)
	}
	if len(rt.reqs) != 0 {
		t.Fatalf("request sent without --yes: %v", rt.reqs)
	}

	if _, err := runCLI(t, "--api-key", "k", "--yes", "--dry-run=false", "source", "update", "src1", "--name", "n2"); err != nil {
		t.Fatalf("with --yes: %v", err)
	}
	if len(rt.reqs) != 1 {
		t.Fatalf("expected one request with --yes, got %v", rt.reqs)
	}
}
