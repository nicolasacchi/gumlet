package commands

import (
	"bytes"
	"strings"
	"testing"
)

func TestCapAgentRows(t *testing.T) {
	var buf bytes.Buffer
	data := []byte(`[1,2,3,4]`)

	if got := capAgentRows(data, 0, &buf); string(got) != string(data) || buf.Len() != 0 {
		t.Fatalf("limit 0 must pass through silently, got %s %q", got, buf.String())
	}
	if got := capAgentRows(data, 4, &buf); string(got) != string(data) || buf.Len() != 0 {
		t.Fatalf("small array must pass through silently, got %s %q", got, buf.String())
	}
	got := capAgentRows(data, 2, &buf)
	if string(got) != `[1,2]` {
		t.Fatalf("got %s, want [1,2]", got)
	}
	note := buf.String()
	if !strings.Contains(note, "2 of 4") || !strings.Contains(note, "CLAUDECODE=0") || strings.Contains(note, "--limit") {
		t.Fatalf("unexpected note %q", note)
	}
	if got := capAgentRows([]byte(`{"a":1}`), 1, &buf); string(got) != `{"a":1}` {
		t.Fatalf("object must pass through, got %s", got)
	}
}
