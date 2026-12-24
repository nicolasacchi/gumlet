package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
	cliconfig "github.com/nicolasacchi/clicore/config"
)

type Project struct {
	APIKey    string `toml:"api_key"`
	Subdomain string `toml:"subdomain,omitempty"`
}

type Config struct {
	DefaultProject string              `toml:"default_project,omitempty"`
	Projects       map[string]*Project `toml:"projects,omitempty"`
}

func configFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "gumlet", "config.toml"), nil
}

func loadConfigFile() (*Config, error) {
	path, err := configFilePath()
	if err != nil {
		return nil, err
	}
	var cfg Config
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("cannot read %s, fix or move it first: %w", path, cliconfig.SafeParseError(err))
	}
	return &cfg, nil
}

// existingConfig loads the file for a command that needs one. A file that
// cannot be read is reported as such, never as a missing file.
func existingConfig() (*Config, error) {
	cfg, err := loadConfigFile()
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no config file found — run 'gumlet config add' first")
	}
	return cfg, err
}

// configForAdd loads the file for config add, which may create it. It starts
// from an empty config only when there is no file: a file that cannot be read
// may hold the keys of other projects, so it must not be replaced.
func configForAdd() (*Config, error) {
	cfg, err := loadConfigFile()
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	}
	return cfg, err
}

// CheckAdd returns the error AddProject would return because of the present
// file, without changing anything.
func CheckAdd() error {
	_, err := configForAdd()
	return err
}

func saveConfigFile(cfg *Config) error {
	path, err := configFilePath()
	if err != nil {
		return err
	}
	// Atomic temp+rename (clicore) — replaces the O_TRUNC write so an
	// interrupted encode can't corrupt a config that already holds credentials.
	return cliconfig.SaveTOML(path, cfg)
}

func resolveProject(cfg *Config, projectFlag string) *Project {
	if cfg == nil {
		return nil
	}
	if projectFlag != "" && cfg.Projects != nil {
		if p, ok := cfg.Projects[projectFlag]; ok {
			return p
		}
		return nil
	}
	if cfg.DefaultProject != "" && cfg.Projects != nil {
		if p, ok := cfg.Projects[cfg.DefaultProject]; ok {
			return p
		}
	}
	return nil
}

// projectFor returns the project to read settings from, nil when there is none.
// A --project that is not in the file is an error: going on with the key of the
// environment would use another account without a word.
func projectFor(projectFlag string) (*Project, error) {
	cfg, err := loadConfigFile()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if projectFlag != "" {
			return nil, fmt.Errorf("project %q not found: there is no config file", projectFlag)
		}
		return nil, nil
	}
	p := resolveProject(cfg, projectFlag)
	if p == nil && projectFlag != "" {
		return nil, fmt.Errorf("project %q not found in the config file ('gumlet config list' shows the names)", projectFlag)
	}
	return p, nil
}

// envAPIKey returns the first API key set in the environment and its variable.
func envAPIKey() (name, key string) {
	for _, name := range []string{"GUMLET_API_KEY", "GUMLET_KEY"} {
		if v := os.Getenv(name); v != "" {
			return name, v
		}
	}
	return "", ""
}

// LoadAPIKey resolves the API key from flag > env > config file. A --project
// that does not exist is refused whatever the source of the key; when a key of
// the environment overrides the one of the given project, stderr says so.
func LoadAPIKey(flagValue, projectFlag string) (string, error) {
	var p *Project
	envName, envKey := envAPIKey()
	if projectFlag != "" || (flagValue == "" && envKey == "") {
		var err error
		if p, err = projectFor(projectFlag); err != nil {
			return "", err
		}
	}
	if flagValue != "" {
		return flagValue, nil
	}
	if envKey != "" {
		if projectFlag != "" && p.APIKey != envKey {
			fmt.Fprintf(os.Stderr, "warning: %s is set and wins over --project %s: the key of the environment is used; unset it to use the project\n", envName, projectFlag)
		}
		return envKey, nil
	}
	if p != nil && p.APIKey != "" {
		return p.APIKey, nil
	}
	return "", fmt.Errorf("API key required: use --api-key flag, GUMLET_API_KEY env var, or run 'gumlet config add'")
}

// LoadSubdomain resolves the subdomain from flag > config file. It fails for a
// --project that does not exist and for a file that cannot be read.
func LoadSubdomain(flagValue, projectFlag string) (string, error) {
	if flagValue != "" && projectFlag == "" {
		return flagValue, nil
	}
	p, err := projectFor(projectFlag)
	if err != nil {
		return "", err
	}
	if flagValue != "" || p == nil {
		return flagValue, nil
	}
	return p.Subdomain, nil
}

// AddProject creates or updates a project. An empty subdomain keeps the stored
// one, so that a new key does not erase it.
func AddProject(name, apiKey, subdomain string) error {
	cfg, err := configForAdd()
	if err != nil {
		return err
	}
	if cfg.Projects == nil {
		cfg.Projects = make(map[string]*Project)
	}
	p := cfg.Projects[name]
	if p == nil {
		p = &Project{}
		cfg.Projects[name] = p
	}
	p.APIKey = apiKey
	if subdomain != "" {
		p.Subdomain = subdomain
	}
	if cfg.DefaultProject == "" {
		cfg.DefaultProject = name
	}
	return saveConfigFile(cfg)
}

// CheckProjectExists returns the same error the real remove/use operations
// return when the named project is missing, without changing anything.
func CheckProjectExists(name string) error {
	cfg, err := existingConfig()
	if err != nil {
		return err
	}
	if _, ok := cfg.Projects[name]; !ok {
		return fmt.Errorf("project %q not found", name)
	}
	return nil
}

func RemoveProject(name string) error {
	cfg, err := existingConfig()
	if err != nil {
		return err
	}
	if _, ok := cfg.Projects[name]; !ok {
		return fmt.Errorf("project %q not found", name)
	}
	delete(cfg.Projects, name)
	if cfg.DefaultProject == name {
		cfg.DefaultProject = ""
		for k := range cfg.Projects {
			cfg.DefaultProject = k
			break
		}
	}
	if len(cfg.Projects) == 0 {
		cfg.Projects = nil
	}
	return saveConfigFile(cfg)
}

func SetDefaultProject(name string) error {
	cfg, err := existingConfig()
	if err != nil {
		return err
	}
	if _, ok := cfg.Projects[name]; !ok {
		return fmt.Errorf("project %q not found", name)
	}
	cfg.DefaultProject = name
	return saveConfigFile(cfg)
}

func ListProjects() (*Config, error) {
	return existingConfig()
}

func MaskKey(key string) string {
	if len(key) <= 10 {
		return "***"
	}
	return key[:8] + "***" + key[len(key)-4:]
}
