package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/nicolasacchi/clicore/cobrahelp"
	cliout "github.com/nicolasacchi/clicore/output"
	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/nicolasacchi/gumlet/internal/config"
	"github.com/nicolasacchi/gumlet/internal/output"
	"github.com/spf13/cobra"
)

var (
	version       = "dev"
	apiKeyFlag    string
	projectFlag   string
	subdomainFlag string
	jsonFlag      bool
	jqFlag        string
	verboseFlag   bool
	quietFlag     bool
)

var rootCmd = &cobra.Command{
	Use:   "gumlet",
	Short: "Gumlet CLI — image CDN management from the command line",
	Long: `gumlet is a CLI for the Gumlet Image CDN API. Manage sources,
purge caches, query analytics, and build transform URLs.

Usage examples:
  gumlet source list
  gumlet cache purge --url https://mysub.gumlet.io/image.jpg --yes
  gumlet analytics summary --source-id abc123
  gumlet transform url https://mysub.gumlet.io/image.jpg --width 300 --format webp`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func SetVersion(v string) {
	version = v
	rootCmd.Version = v
}

func Execute() error {
	err := cobrahelp.Execute(rootCmd)
	return handleDryRun(rootCmd.OutOrStdout(), err)
}

// handleDryRun turns a client DryRunError into a printed preview and exit 0.
func handleDryRun(w io.Writer, err error) error {
	var dre *client.DryRunError
	if errors.As(err, &dre) {
		_, _ = fmt.Fprintln(w, dre.Describe())
		return nil
	}
	return err
}

func getClient() (*client.Client, error) {
	apiKey, err := config.LoadAPIKey(apiKeyFlag, projectFlag)
	if err != nil {
		return nil, err
	}
	c := client.New(apiKey, "", verboseFlag)
	c.SetDryRun(dryRunFlag)
	return c, nil
}

func getSubdomain() (string, error) {
	return config.LoadSubdomain(subdomainFlag, projectFlag)
}

func isJSONMode() bool {
	return output.IsJSON(jsonFlag, jqFlag)
}

func printData(command string, data []byte) error {
	// Agent-mode row cap: gumlet has no list-limit flag, so under CLAUDECODE an
	// unbounded array (e.g. source list) caps to AgentRowCap; humans unbounded.
	data = capAgentRows(data, cliout.ResolveLimit(0), os.Stderr)
	return output.PrintData(command, data, isJSONMode(), jqFlag)
}

func init() {
	rootCmd.PersistentFlags().StringVar(&apiKeyFlag, "api-key", "", "Gumlet API key (overrides GUMLET_API_KEY env var)")
	rootCmd.PersistentFlags().StringVar(&projectFlag, "project", "", "Use a named project from config file")
	rootCmd.PersistentFlags().StringVarP(&subdomainFlag, "subdomain", "s", "", "Gumlet subdomain (overrides config)")
	rootCmd.PersistentFlags().BoolVar(&jsonFlag, "json", false, "Force JSON output (auto-enabled when stdout is not a TTY)")
	rootCmd.PersistentFlags().StringVar(&jqFlag, "jq", "", "Apply gjson path filter to JSON output")
	rootCmd.PersistentFlags().BoolVarP(&verboseFlag, "verbose", "v", false, "Print request/response details to stderr")
	rootCmd.PersistentFlags().BoolVarP(&quietFlag, "quiet", "q", false, "Suppress non-error output")
}

// capAgentRows truncates a top-level JSON array to limit rows (0 = unbounded).
// gumlet has no row-limit flag, so the stderr note names the only switch that
// lifts the cap: setting CLAUDECODE=0 in the environment.
func capAgentRows(data []byte, limit int, w io.Writer) []byte {
	if limit <= 0 {
		return data
	}
	var arr []json.RawMessage
	if json.Unmarshal(data, &arr) != nil || len(arr) <= limit {
		return data
	}
	capped, err := json.Marshal(arr[:limit])
	if err != nil {
		return data
	}
	_, _ = fmt.Fprintf(w, "note: output capped to %d of %d rows (agent mode); gumlet has no row-limit flag, run with CLAUDECODE=0 for all rows\n", limit, len(arr))
	return capped
}
