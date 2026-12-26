package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/nicolasacchi/gumlet/internal/commands"
	"github.com/nicolasacchi/gumlet/internal/output"
)

var version = "dev"

func main() {
	commands.SetVersion(version)
	if err := commands.Execute(); err != nil {
		os.Exit(report(err))
	}
}

// report prints err and returns the exit code.
func report(err error) int {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		output.PrintError(apiErr.Error(), apiErr.StatusCode)
		fmt.Fprintln(os.Stderr, "Error:", apiErr.Error())
		if apiErr.Hint != "" {
			fmt.Fprintln(os.Stderr, "Hint:", apiErr.Hint)
		}
		return apiErr.ExitCode()
	}
	var reported *commands.ReportedError
	if !errors.As(err, &reported) {
		output.PrintError(err.Error(), 0)
	}
	fmt.Fprintln(os.Stderr, "Error:", err)
	return 1
}
