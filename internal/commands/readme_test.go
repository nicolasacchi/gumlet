package commands

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var shellWord = regexp.MustCompile(`"[^"]*"|\S+`)

// readmeExamples returns the arguments of every line of README.md that runs the
// tool, with continuation lines joined and comments and pipes removed.
func readmeExamples(t *testing.T, tool string) [][]string {
	t.Helper()
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\\\n", " "), "\n") {
		line, _, _ = strings.Cut(line, " #")
		if i := strings.LastIndex(line, "| "+tool+" "); i >= 0 {
			line = line[i+2:]
		}
		// "[...]" marks optional arguments: this is a synopsis, not an example.
		if !strings.HasPrefix(line, tool+" ") || strings.Contains(line, "[-") {
			continue
		}
		words := shellWord.FindAllString(line, -1)[1:]
		for i, w := range words {
			words[i] = strings.Trim(w, `"`)
		}
		out = append(out, words)
	}
	if len(out) == 0 {
		t.Fatal("no example found in README.md")
	}
	return out
}

// Every README example must parse, have the required flags, and confirm the
// verbs that refuse to run without --yes.
func TestReadmeExamplesAreComplete(t *testing.T) {
	confirm := map[string]bool{"source update": true, "source delete": true, "cache purge": true}
	reset := func(c *cobra.Command) {
		c.Flags().VisitAll(func(f *pflag.Flag) {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		})
	}
	for _, args := range readmeExamples(t, "gumlet") {
		cmd, rest, err := rootCmd.Find(args)
		if err != nil {
			t.Errorf("%v: %v", args, err)
			continue
		}
		reset(cmd)
		if err := cmd.ParseFlags(rest); err != nil {
			t.Errorf("%v: %v", args, err)
		} else if err := cmd.ValidateRequiredFlags(); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if confirm[strings.TrimPrefix(cmd.CommandPath(), "gumlet ")] && !yesFlag && !dryRunFlag {
			t.Errorf("%v: needs --yes or --dry-run", args)
		}
		reset(cmd)
	}
}
