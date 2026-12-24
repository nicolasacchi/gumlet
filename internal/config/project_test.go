package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stderrOf returns what fn writes to stderr.
func stderrOf(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old }()
	fn()
	_ = f.Close()
	out, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestLoadAPIKey_Project(t *testing.T) {
	const envVar, altVar = "GUMLET_API_KEY", "GUMLET_KEY"
	tests := []struct {
		name, flag, env, alt, project string
		noFile                        bool
		want, wantErr, wantWarning    string
	}{
		{name: "unknown project with environment key", env: "env-key", project: "typo", wantErr: `"typo" not found`},
		{name: "unknown project with second environment key", alt: "alt-key", project: "typo", wantErr: `"typo" not found`},
		{name: "unknown project with --api-key", flag: "flag-key", project: "typo", wantErr: `"typo" not found`},
		{name: "unknown project alone", project: "typo", wantErr: `"typo" not found`},
		{name: "unknown project, no file", env: "env-key", project: "typo", noFile: true, wantErr: "no config file"},
		{name: "known project", project: "other", want: "other-key"},
		{name: "known project, environment wins", env: "env-key", project: "other", want: "env-key", wantWarning: envVar},
		{name: "known project, second environment key wins", alt: "alt-key", project: "other", want: "alt-key", wantWarning: altVar},
		{name: "same key in both places", env: "other-key", project: "other", want: "other-key"},
		{name: "no --project, environment key", env: "env-key", want: "env-key"},
		{name: "no --project, default project", want: "main-key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv(envVar, tt.env)
			t.Setenv(altVar, tt.alt)
			if !tt.noFile {
				for _, name := range []string{"main", "other"} {
					if err := AddProject(name, name+"-key", ""); err != nil {
						t.Fatal(err)
					}
				}
			}
			var key string
			var err error
			warning := stderrOf(t, func() { key, err = LoadAPIKey(tt.flag, tt.project) })
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || key != tt.want {
				t.Fatalf("key = %q, err = %v, want %q", key, err, tt.want)
			}
			if tt.wantWarning == "" && warning != "" {
				t.Errorf("unexpected warning %q", warning)
			}
			if !strings.Contains(warning, tt.wantWarning) || strings.Contains(warning, "-key") {
				t.Errorf("warning = %q, want %q and no key", warning, tt.wantWarning)
			}
		})
	}
}

func TestLoadSubdomain_UnknownProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := AddProject("main", "main-key", "main-sub"); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"", "my-sub"} {
		if sub, err := LoadSubdomain(flag, "typo"); err == nil || sub != "" {
			t.Errorf("flag %q: sub = %q, err = %v, want an error", flag, sub, err)
		}
	}
}

func TestAddProject_KeepsStoredSubdomain(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, p := range []struct{ key, sub, want string }{
		{"key-1", "sub-1", "sub-1"}, {"key-2", "", "sub-1"}, {"key-3", "sub-3", "sub-3"},
	} {
		if err := AddProject("main", p.key, p.sub); err != nil {
			t.Fatal(err)
		}
		cfg, err := ListProjects()
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Projects["main"]; got.APIKey != p.key || got.Subdomain != p.want {
			t.Errorf("after %+v: %+v", p, got)
		}
	}
}
