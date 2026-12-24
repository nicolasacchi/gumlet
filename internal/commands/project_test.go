package commands

import (
	"strings"
	"testing"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/nicolasacchi/gumlet/internal/config"
)

// An unknown --project must stop every command, also with a key in the
// environment: the request would go to another account.
func TestUnknownProjectStopsTheCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GUMLET_API_KEY", "env-key")
	if err := config.AddProject("main", "k12345678", "main-sub"); err != nil {
		t.Fatal(err)
	}
	rt := &recordingTransport{}
	client.DefaultTransport = rt
	t.Cleanup(func() {
		client.DefaultTransport = nil
		apiKeyFlag, projectFlag, subdomainFlag, cachePath, cacheURL = "", "", "", "", ""
		dryRunFlag, yesFlag = false, false
	})
	for _, args := range [][]string{
		{"source", "list"},
		{"source", "update", "src1", "--name", "n", "--yes"},
		{"cache", "purge", "--url", "https://ns.gumlet.io/a.jpg", "--dry-run"},
		{"config", "current"},
	} {
		_, err := runCLI(t, append([]string{"--api-key=", "--project", "typo"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), `"typo" not found`) {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if len(rt.reqs) != 0 {
		t.Errorf("requests sent: %v", rt.reqs)
	}
}
