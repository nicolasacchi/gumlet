package commands

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// fakeAPI answers GET with get and every other method with post, and records
// "METHOD path body".
type fakeAPI struct {
	get, post string
	status    int // of the GET
	reqs      []string
}

func (f *fakeAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	line := r.Method + " " + r.URL.EscapedPath()
	if r.Body != nil {
		body, _ := io.ReadAll(r.Body)
		line += " " + string(body)
	}
	f.reqs = append(f.reqs, strings.TrimSpace(line))
	status, answer := 200, f.post
	if r.Method == http.MethodGet {
		answer = f.get
		if f.status != 0 {
			status = f.status
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer)), Request: r}, nil
}

// runWrite runs one command against api and returns what it printed on stdout
// and on cobra's writers.
func runWrite(t *testing.T, api *fakeAPI, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	client.DefaultTransport = api
	resetAll(rootCmd)
	t.Cleanup(func() { client.DefaultTransport = nil; resetAll(rootCmd) })
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	orig := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = orig }()
	out, err := runCLI(t, append([]string{"--api-key", "k", "--json"}, args...)...)
	stdout, _ := os.ReadFile(f.Name())
	return string(stdout) + out, err
}

func resetAll(c *cobra.Command) {
	set := func(f *pflag.Flag) { _ = f.Value.Set(f.DefValue); f.Changed = false }
	c.PersistentFlags().VisitAll(set)
	c.Flags().VisitAll(set)
	for _, sub := range c.Commands() {
		resetAll(sub)
	}
}

func wantExit3(t *testing.T, api *fakeAPI, err error, text string) {
	t.Helper()
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.ExitCode() != 3 || !strings.Contains(err.Error(), text) {
		t.Errorf("want exit 3 with %q, got %v", text, err)
	}
	for _, req := range api.reqs {
		if !strings.HasPrefix(req, "GET ") {
			t.Errorf("sent %s", req)
		}
	}
}

func TestCachePurgeSendsPaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"query and fragment dropped", []string{"--url", "https://ns.gumlet.io/a/b%20c.jpg?w=100#x"}, []string{`POST /v1/purge/ns {"paths":["a/b%20c.jpg"]}`}},
		{"batches", []string{"--urls", "https://ns.gumlet.io/1.jpg,https://NS.gumlet.io/2.jpg,http://ns.gumlet.io/3.jpg", "--batch-size", "2"},
			[]string{`POST /v1/purge/ns {"paths":["1.jpg","2.jpg"]}`, `POST /v1/purge/ns {"paths":["3.jpg"]}`}},
		{"path", []string{"--path", "/a/1.jpg", "-s", "ns"}, []string{`POST /v1/purge/ns {"paths":["a/1.jpg"]}`}},
		{"path without a slash", []string{"--path", "a/1.jpg", "-s", "ns"}, []string{`POST /v1/purge/ns {"paths":["a/1.jpg"]}`}},
		{"custom domain", []string{"--url", "https://img.example.com/1.jpg", "-s", "ns"}, []string{`POST /v1/purge/ns {"paths":["1.jpg"]}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakeAPI{post: `{"status":"pending"}`}
			out, err := runWrite(t, api, append([]string{"cache", "purge", "--yes"}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(api.reqs, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("requests = %q, want %q", api.reqs, tc.want)
			}
			if !strings.Contains(out, `"status": "pending"`) || strings.Contains(out, "purged") {
				t.Errorf("want the status of the API, got %s", out)
			}
			api.reqs = nil
			out, err = runWrite(t, api, append([]string{"cache", "purge", "--dry-run"}, tc.args...)...)
			if err != nil || len(api.reqs) != 0 || !strings.Contains(out, `"path": "`) {
				t.Errorf("dry run: %v, requests %q, output %s", err, api.reqs, out)
			}
		})
	}
}

func TestCachePurgeWithoutAStatusFails(t *testing.T) {
	for _, answer := range []string{`{}`, `[]`, ``, `ok`} {
		out, err := runWrite(t, &fakeAPI{post: answer}, "cache", "purge", "--yes", "--url", "https://ns.gumlet.io/1.jpg")
		if err == nil || !strings.Contains(out, "not confirmed") {
			t.Errorf("answer %q: want a failure, got %v, %s", answer, err, out)
		}
	}
}

func TestCachePurgeRefuses(t *testing.T) {
	for _, tc := range []struct {
		text string
		args []string
	}{
		{"does not belong to ns.gumlet.io", []string{"--url", "https://other.gumlet.io/1.jpg", "-s", "ns"}},
		{"does not belong to ns.gumlet.io", []string{"--urls", "https://ns.gumlet.io/1.jpg,https://other.gumlet.io/1.jpg"}},
		{"is not on gumlet.io", []string{"--url", "https://img.example.com/1.jpg"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io/"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io?w=1"}},
		{"has no image path", []string{"--path", "/", "-s", "ns"}},
		{"has no image path", []string{"--path", "//", "-s", "ns"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io//"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io/%2F"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io/./"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io/a/%2e%2e/"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io/*"}},
		{"has no image path", []string{"--url", "https://ns.gumlet.io/%2A%2A/*.*"}},
		{"is not an http(s) URL", []string{"--url", "ns.gumlet.io/1.jpg"}},
		{"is not an http(s) URL", []string{"--url", "/1.jpg", "-s", "ns"}},
		{"write a literal % as %25", []string{"--path", "/50%.jpg", "-s", "ns"}},
		{"write a literal % as %25", []string{"--url", "https://ns.gumlet.io/50%.jpg"}},
		{"not a URL", []string{"--path", "https://ns.gumlet.io/1.jpg", "-s", "ns"}},
	} {
		for _, mode := range []string{"--yes", "--dry-run"} {
			api := &fakeAPI{post: `{"status":"pending"}`}
			_, err := runWrite(t, api, append([]string{"cache", "purge", mode}, tc.args...)...)
			wantExit3(t, api, err, tc.text)
		}
	}
}

func TestSourceUpdateBody(t *testing.T) {
	const webfolder = `{"id":"s1","type":"webfolder","webfolder":{"base_url":"https://old.example","extra":1}}`
	api := &fakeAPI{get: webfolder, post: `{"id":"s1","type":"webfolder","webfolder":{"base_url":"https://new.example/"}}`}
	args := []string{"source", "update", "s1", "--origin-url", "https://new.example"}
	if _, err := runWrite(t, api, append(args, "--yes")...); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /v1/image/sources/s1", `POST /v1/image/sources/s1 {"type":"webfolder","webfolder":{"base_url":"https://new.example","extra":1}}`}
	if strings.Join(api.reqs, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %q, want %q", api.reqs, want)
	}

	// The API answers with the old value: this is not a success.
	if _, err := runWrite(t, &fakeAPI{get: webfolder, post: webfolder}, append(args, "--yes")...); !errors.As(err, new(*ReportedError)) || !strings.Contains(err.Error(), "does not show the new origin URL") {
		t.Errorf("want an unconfirmed update, got %v", err)
	}
	named := &fakeAPI{post: `{"name":"n2"}`}
	if _, err := runWrite(t, named, "source", "update", "s1", "--name", "n2", "--yes"); err != nil || len(named.reqs) != 1 {
		t.Errorf("name only: %v, requests %q", err, named.reqs)
	}

	for _, get := range []fakeAPI{{get: `{"message":"no"}`, status: 404}, {get: `{}`}, {get: `<html>`}} {
		if _, err := runWrite(t, &get, append(args, "--yes")...); err == nil || len(get.reqs) != 1 {
			t.Errorf("GET %s: want an error and no POST, got %v, %q", get.get, err, get.reqs)
		}
	}

	aws := &fakeAPI{get: `{"id":"s1","type":"aws","aws":{}}`}
	_, err := runWrite(t, aws, append(args, "--yes")...)
	wantExit3(t, aws, err, "of type aws")
	empty := &fakeAPI{}
	_, err = runWrite(t, empty, "source", "update", "s1", "--yes")
	wantExit3(t, empty, err, "nothing to update")
	_, err = runWrite(t, empty, "source", "update", "", "--name", "n", "--yes")
	wantExit3(t, empty, err, "id is empty")
}

func TestSourceCreateBody(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(key, []byte(`{"private_key":"a\"b"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bucket := []string{"--bucket", "b", "--region", "r", "--access-key", "AK", "--secret-key", "SK"}
	const fourKeys = `{"access_key":"AK","bucket_name":"b","bucket_region":"r","secret":"SK"}`
	for _, tc := range []struct {
		types []string
		args  []string
		want  string
	}{
		{[]string{"webfolder", "web_folder"}, []string{"--origin-url", "https://o.example"}, `{"namespace":"ns","type":"webfolder","webfolder":{"base_url":"https://o.example"}}`},
		{[]string{"aws", "s3"}, bucket, `{"aws":` + fourKeys + `,"namespace":"ns","type":"aws"}`},
		{[]string{"dostorage", "do_spaces"}, bucket, `{"dostorage":` + fourKeys + `,"namespace":"ns","type":"dostorage"}`},
		{[]string{"gcs"}, []string{"--bucket", "b", "--service-account-key-file", key}, `{"gcs":{"bucket_name":"b","service_account_key":"{\"private_key\":\"a\\\"b\"}"},"namespace":"ns","type":"gcs"}`},
		{[]string{"webfolder"}, []string{"--origin-url", "https://o.example", "--name", "n", "--cdn-type", "gumlet"}, `{"cdn_type":"gumlet","name":"n","namespace":"ns","type":"webfolder","webfolder":{"base_url":"https://o.example"}}`},
	} {
		for _, typ := range tc.types {
			args := append([]string{"source", "create", "--namespace", "ns", "--type", typ}, tc.args...)
			api := &fakeAPI{post: `{"id":"x"}`}
			if _, err := runWrite(t, api, args...); err != nil {
				t.Errorf("%s: %v", typ, err)
			}
			if len(api.reqs) != 1 || api.reqs[0] != "POST /v1/image/sources "+tc.want {
				t.Errorf("%s: requests = %q, want %s", typ, api.reqs, tc.want)
			}
			// The preview shows no credential.
			api = &fakeAPI{}
			out, err := runWrite(t, api, append(args, "--dry-run")...)
			if err != nil || len(api.reqs) != 0 || !strings.Contains(out, "would send POST") {
				t.Errorf("%s: dry run: %v, %q, %s", typ, err, api.reqs, out)
			}
			for _, secret := range []string{`"AK"`, `"SK"`, "private_key"} {
				if strings.Contains(out, secret) {
					t.Errorf("%s: the dry run shows %s: %s", typ, secret, out)
				}
			}
		}
	}

	notJSON := filepath.Join(t.TempDir(), "key.txt")
	if err := os.WriteFile(notJSON, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ text, args string }{
		{"not supported", "--type custom --origin-url https://o.example"},
		{"not supported", "--type nope"},
		{"--origin-url", "--type webfolder"},
		{"--region, --access-key, --secret-key", "--type s3 --bucket b"},
		{"--service-account-key-file", "--type gcs --bucket b"},
		{"is not the JSON key", "--type gcs --bucket b --service-account-key-file " + notJSON},
		{"--bucket is not used", "--type webfolder --origin-url https://o.example --bucket b"},
	} {
		api := &fakeAPI{}
		_, err := runWrite(t, api, append([]string{"source", "create", "--namespace", "ns"}, strings.Fields(tc.args)...)...)
		wantExit3(t, api, err, tc.text)
	}
}

func TestPurgeResultIsValidJSON(t *testing.T) {
	out, err := runWrite(t, &fakeAPI{post: `{"status":"pending"}`}, "cache", "purge", "--yes", "--url", "https://ns.gumlet.io/1.jpg")
	var rows []PurgeResult
	if err != nil || json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 1 || rows[0] != (PurgeResult{URL: "https://ns.gumlet.io/1.jpg", Path: "1.jpg", Status: "pending"}) {
		t.Errorf("rows = %+v, %v, %s", rows, err, out)
	}
}
