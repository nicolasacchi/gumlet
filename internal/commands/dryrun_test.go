package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/nicolasacchi/gumlet/internal/config"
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
	if err := config.AddProject("p1", "k12345678", ""); err != nil {
		t.Fatal(err)
	}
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
		resetAll(rootCmd) // create and update share variables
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
	t.Cleanup(func() { dryRunFlag = false })
	if err := config.AddProject("p1", "k12345678", ""); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(home, ".config", "gumlet", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"config", "add", "p1", "--api-key", "k12345678", "--dry-run"},
		{"config", "use", "p1", "--dry-run"},
		{"config", "remove", "p1", "--dry-run"},
	} {
		if _, err := runCLI(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	after, err := os.ReadFile(filepath.Join(home, ".config", "gumlet", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("dry-run changed the config file:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestSourceUpdate_RequiresConfirm(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rt := &recordingTransport{}
	client.DefaultTransport = rt
	t.Cleanup(func() { client.DefaultTransport = nil; yesFlag = false; dryRunFlag = false })

	resetAll(rootCmd)
	_, err := runCLI(t, "--api-key", "k", "--yes=false", "--dry-run=false", "source", "update", "src1", "--name", "n2")
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.ExitCode() != 6 {
		t.Fatalf("expected write_locked (exit 6) without --yes, got %v", err)
	}
	if len(rt.reqs) != 0 {
		t.Fatalf("request sent without --yes: %v", rt.reqs)
	}

	// The fake answers {}, which does not show the new name.
	if _, err := runCLI(t, "--api-key", "k", "--yes", "--dry-run=false", "source", "update", "src1", "--name", "n2"); !errors.As(err, new(*ReportedError)) || !strings.Contains(err.Error(), "does not show the new name") {
		t.Fatalf("with --yes: %v", err)
	}
	if len(rt.reqs) != 1 {
		t.Fatalf("expected one request with --yes, got %v", rt.reqs)
	}
}

func TestConfigDryRun_ValidatesProjectExists(t *testing.T) {
	for _, seeded := range []bool{false, true} {
		for _, verb := range []string{"use", "remove"} {
			t.Run(fmt.Sprintf("%s seeded=%v", verb, seeded), func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				t.Cleanup(func() { dryRunFlag = false })
				if seeded {
					if err := config.AddProject("other", "k12345678", ""); err != nil {
						t.Fatal(err)
					}
				}
				_, dryErr := runCLI(t, "--dry-run", "config", verb, "zz-not-a-project")
				if dryErr == nil {
					t.Fatal("dry-run must fail for a missing project")
				}
				if seeded && !strings.Contains(dryErr.Error(), "not found") {
					t.Fatalf("unexpected error %v", dryErr)
				}
				_, realErr := runCLI(t, "--dry-run=false", "config", verb, "zz-not-a-project")
				if realErr == nil || realErr.Error() != dryErr.Error() {
					t.Fatalf("dry-run error %q must match real run error %v", dryErr, realErr)
				}
			})
		}
	}
}

// A config file with a syntax error may hold other keys: no command may replace
// it or call it missing.
func TestConfig_BrokenFileIsReportedAndKept(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUMLET_API_KEY", "")
	t.Setenv("GUMLET_KEY", "")
	t.Cleanup(func() { dryRunFlag = false; configAPIKeyFlag = "" })
	dir := filepath.Join(home, ".config", "gumlet")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	broken := "[projects.old]\napi_key = \"old-key\"\nsubdomain = \"unclosed\n"
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"config", "add", "new", "--api-key", "k12345678"},
		{"config", "remove", "old"},
		{"config", "use", "old"},
		{"config", "list"},
		{"config", "current"},
		{"source", "list", "--api-key="},
	} {
		for _, dry := range []string{"--dry-run=false", "--dry-run"} {
			_, err := runCLI(t, append([]string{dry}, args...)...)
			if err == nil || !strings.Contains(err.Error(), "config.toml") || strings.Contains(err.Error(), "old-key") {
				t.Errorf("%v %s: err = %v, want the file named", args, dry, err)
			}
			if got, _ := os.ReadFile(path); string(got) != broken {
				t.Fatalf("%v %s: the file was changed:\n%s", args, dry, got)
			}
		}
	}
}

// The parser quotes the text it stops at, and names the last key it read. Either
// can be part of an API key.
func TestConfig_BrokenFileErrorShowsNoKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUMLET_API_KEY", "")
	t.Setenv("GUMLET_KEY", "")
	t.Cleanup(func() { dryRunFlag = false; configAPIKeyFlag = "" })
	dir := filepath.Join(home, ".config", "gumlet")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, line := range map[string]string{
		"no quotes":        "api_key = SECRETVALUE1234",
		"no opening quote": "api_key = SECRETVALUE1234\"",
		"no equals sign":   "api_key SECRETVALUE1234",
		"key on own line":  "SECRETVALUE1234=",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[projects.old]\n"+line+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{
				{"config", "add", "new", "--api-key", "k12345678", "--dry-run=false"},
				{"source", "list", "--api-key=", "--dry-run=false"},
			} {
				_, err := runCLI(t, args...)
				if err == nil || !strings.Contains(err.Error(), "config.toml") || !strings.Contains(err.Error(), "line 2") {
					t.Fatalf("%v: err = %v, want the file and the line", args, err)
				}
				if strings.Contains(err.Error(), "SEC") {
					t.Errorf("%v: the error shows part of the key: %v", args, err)
				}
			}
		})
	}
}

func TestConfigDryRun_ExistingProjectSucceedsWithoutChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Cleanup(func() { dryRunFlag = false; configAPIKeyFlag = "" })
	if _, err := runCLI(t, "--dry-run=false", "config", "add", "p1", "--api-key", "abcdefghijklmnop"); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"use", "remove"} {
		out, err := runCLI(t, "--dry-run", "config", verb, "p1")
		if err != nil || !strings.Contains(out, "no changes made") {
			t.Fatalf("%s: out=%q err=%v", verb, out, err)
		}
	}
	if err := config.CheckProjectExists("p1"); err != nil {
		t.Fatalf("dry-run removed the project: %v", err)
	}
}
