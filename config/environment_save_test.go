package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Environment variables override the config file; saving a change made in the
// page must not copy them into it.
func TestSaveKeepsEnvironmentOverridesOutOfTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "tmdb:\n  api_key: from-file\njobs:\n  global_limit_movies: 2\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", dir)
	t.Setenv("TMDB_API_KEY", "secret-from-compose")
	t.Setenv("RADARR_API_KEY", "radarr-from-compose")
	t.Setenv("JOBS_GLOBAL_LIMIT_MOVIES", "3")
	t.Setenv("JOBS_GLOBAL_PERIOD", "weekly")

	cfg, err := New("prod")
	if err != nil {
		t.Fatal(err)
	}
	// A change made in Settings goes through a clone, as the page's does.
	candidate, err := cfg.Clone()
	if err != nil {
		t.Fatal(err)
	}
	candidate.Radarr.URL = "http://radarr:7878"
	if err := candidate.Save(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	saved := string(data)
	for _, leaked := range []string{"secret-from-compose", "radarr-from-compose", "global_limit_movies: 3", "global_period"} {
		if strings.Contains(saved, leaked) {
			t.Errorf("saved file contains %q from the environment:\n%s", leaked, saved)
		}
	}
	for _, kept := range []string{"api_key: from-file", "global_limit_movies: 2", "url: http://radarr:7878"} {
		if !strings.Contains(saved, kept) {
			t.Errorf("saved file lost %q:\n%s", kept, saved)
		}
	}

	// The running configuration still uses the environment values.
	if candidate.TMDB.APIKey != "secret-from-compose" || candidate.Jobs.GlobalLimitMovies != 3 {
		t.Fatalf("running config lost overrides: tmdb=%q limit=%d", candidate.TMDB.APIKey, candidate.Jobs.GlobalLimitMovies)
	}

	// Without the variables, the file's own values come back.
	for _, name := range []string{"TMDB_API_KEY", "RADARR_API_KEY", "JOBS_GLOBAL_LIMIT_MOVIES", "JOBS_GLOBAL_PERIOD"} {
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	reloaded, err := New("prod")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.TMDB.APIKey != "from-file" || reloaded.Radarr.APIKey != "" || reloaded.Jobs.GlobalLimitMovies != 2 || reloaded.Jobs.GlobalPeriod != "daily" || reloaded.Radarr.URL != "http://radarr:7878" {
		t.Fatalf("reloaded: tmdb=%q radarr=%q limit=%d period=%q url=%q", reloaded.TMDB.APIKey, reloaded.Radarr.APIKey, reloaded.Jobs.GlobalLimitMovies, reloaded.Jobs.GlobalPeriod, reloaded.Radarr.URL)
	}
}

// A first save with no config file yet leaves environment values out too.
func TestFirstSaveWithoutAFileKeepsEnvironmentOut(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CONFIG_PATH", dir)
	t.Chdir(t.TempDir())
	t.Setenv("SONARR_API_KEY", "sonarr-from-compose")

	cfg, err := New("prod")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sonarr.APIKey != "sonarr-from-compose" {
		t.Fatalf("override not applied: %q", cfg.Sonarr.APIKey)
	}
	candidate, err := cfg.Clone()
	if err != nil {
		t.Fatal(err)
	}
	candidate.ConfigFilePath = filepath.Join(dir, "config.yaml")
	candidate.Sonarr.URL = "http://sonarr:8989"
	if err := candidate.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(candidate.ConfigFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sonarr-from-compose") || !strings.Contains(string(data), "url: http://sonarr:8989") {
		t.Fatalf("unexpected file:\n%s", data)
	}
}
