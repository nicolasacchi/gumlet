package commands

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/nicolasacchi/gumlet/internal/client"
)

var (
	shellWord    = regexp.MustCompile(`"[^"]*"|'[^']*'|\S+`)
	helpExamples = regexp.MustCompile(`(?i)examples?:\n`)
)

// toolExamples returns the arguments of every line of text that runs gumlet,
// with continuation lines joined and comments and pipes removed.
func toolExamples(text string) [][]string {
	var out [][]string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		line, _, _ = strings.Cut(strings.TrimSpace(line), " #")
		if i := strings.LastIndex(line, "| gumlet "); i >= 0 {
			line = line[i+2:]
		}
		// "[...]" marks optional arguments: this is a synopsis, not an example.
		if !strings.HasPrefix(line, "gumlet ") || strings.Contains(line, "[-") {
			continue
		}
		words := shellWord.FindAllString(line, -1)[1:]
		for i, w := range words {
			words[i] = strings.Trim(w, `"'`)
		}
		out = append(out, words)
	}
	return out
}

// Every example in README.md and the help texts must parse, have the required
// flags, and confirm the verbs that refuse to run without --yes. The examples
// run against a fake transport, so a verb that gets the gate later is covered
// too; errors other than the refusal are ignored.
func TestExamplesAreComplete(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{"README.md": string(raw)}
	var addHelp func(c *cobra.Command)
	addHelp = func(c *cobra.Command) {
		if at := helpExamples.FindStringIndex(c.Long); at != nil {
			sources[c.CommandPath()+" --help"] = c.Long[at[1]:]
		}
		for _, sub := range c.Commands() {
			addHelp(sub)
		}
	}
	addHelp(rootCmd)

	t.Setenv("HOME", t.TempDir())
	t.Setenv("GUMLET_API_KEY", "k")
	client.DefaultTransport = &recordingTransport{}
	t.Cleanup(func() { client.DefaultTransport = nil })
	// cache purge reads its URLs, from this file or stdin, before the gate.
	t.Chdir(t.TempDir())
	if err := os.WriteFile("urls.txt", []byte("https://ns.gumlet.io/a.jpg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origStdin := os.Stdin
	t.Cleanup(func() { os.Stdin = origStdin })

	reset := func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	}
	for source, text := range sources {
		examples := toolExamples(text)
		if len(examples) == 0 {
			t.Errorf("%s: no example found", source)
		}
		for _, args := range examples {
			line := source + ": gumlet " + strings.Join(args, " ")
			cmd, rest, err := rootCmd.Find(args)
			if err != nil {
				t.Errorf("%s: %v", line, err)
				continue
			}
			if err := cmd.ParseFlags(rest); err != nil {
				t.Errorf("%s: %v", line, err)
			} else if err := errors.Join(cmd.ValidateRequiredFlags(), cmd.ValidateArgs(cmd.Flags().Args())); err != nil {
				t.Errorf("%s: %v", line, err)
			}
			cmd.Flags().VisitAll(reset)

			stdin, err := os.Open("urls.txt")
			if err != nil {
				t.Fatal(err)
			}
			os.Stdin = stdin
			_, err = runCLI(t, args...)
			stdin.Close()
			var apiErr *client.APIError
			if errors.As(err, &apiErr) && apiErr.Kind == "write_locked" {
				t.Errorf("%s: needs --yes or --dry-run", line)
			}
			cmd.Flags().VisitAll(reset)
		}
	}
}
