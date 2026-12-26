package main

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/nicolasacchi/gumlet/internal/commands"
)

// A command that has printed its result must not get a second JSON document on
// stdout.
func TestAReportedErrorGoesToStderrOnly(t *testing.T) {
	for _, tc := range []struct {
		err    error
		stdout bool
	}{
		{&commands.ReportedError{}, false},
		{errors.New("boom"), true},
	} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		orig := os.Stdout
		os.Stdout = w
		code := report(tc.err)
		os.Stdout = orig
		_ = w.Close()
		out, _ := io.ReadAll(r)
		if code != 1 || (len(out) > 0) != tc.stdout {
			t.Errorf("%T: exit %d, stdout %q", tc.err, code, out)
		}
	}
}
