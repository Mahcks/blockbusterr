//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

// TestSettingsConnectionChecks drives the Settings page's "Test connection"
// buttons and profile and folder dropdowns against the real services.
func TestSettingsConnectionChecks(t *testing.T) {
	saveSettings(t, nil)
	services := []struct {
		name, url, key string
	}{
		{"radarr", radarrInternal, radarrKey},
		{"sonarr", sonarrInternal, sonarrKey},
		{"jellyseerr", seerrInternal, env.seerrAPIKey},
	}
	for _, service := range services {
		t.Run(service.name, func(t *testing.T) {
			var ok struct{ Connected bool }
			if err := blockbusterr(http.MethodPost, "/v1/"+service.name+"/validate", map[string]string{"url": service.url, "api_key": service.key, "test": "true"}, &ok); err != nil || !ok.Connected {
				t.Errorf("right key: connected %v, err %v", ok.Connected, err)
			}
			for problem, body := range map[string]map[string]string{
				"wrong key":   {"url": service.url, "api_key": "wrongkey0000000000000000000000000", "test": "true"},
				"unreachable": {"url": "http://nothing-listens-here:1", "api_key": service.key, "test": "true"},
			} {
				var result struct{ Connected bool }
				err := blockbusterr(http.MethodPost, "/v1/"+service.name+"/validate", body, &result)
				var apiErr *apiError
				if !errors.As(err, &apiErr) || apiErr.Status < 400 || result.Connected {
					t.Errorf("%s: want an error status and connected false, got err %v, connected %v", problem, err, result.Connected)
				}
			}
		})
	}

	for _, service := range services[:2] {
		credentials := map[string]string{"url": service.url, "api_key": service.key}
		var profiles struct {
			Data []struct {
				ID   int
				Name string
			}
		}
		if err := blockbusterr(http.MethodPost, "/v1/"+service.name+"/quality-profiles", credentials, &profiles); err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, profile := range profiles.Data {
			names = append(names, profile.Name)
		}
		if !slices.Contains(names, "HD-1080p") {
			t.Errorf("%s quality profiles = %v, want HD-1080p among them", service.name, names)
		}
		var folders struct {
			Data []struct{ Path string }
		}
		if err := blockbusterr(http.MethodPost, "/v1/"+service.name+"/root-folders", credentials, &folders); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"radarr": "/movies", "sonarr": "/tv"}[service.name]
		if len(folders.Data) != 1 || folders.Data[0].Path != want {
			t.Errorf("%s root folders = %+v, want %s", service.name, folders.Data, want)
		}
	}
}

// recreateBlockbusterr restarts Blockbusterr's container, with dry run on or
// off. Its data is in memory, so it starts empty: tests save their settings.
func recreateBlockbusterr(t *testing.T, dryRun bool) {
	t.Helper()
	cmd := exec.Command("docker", "compose", "-f", env.composeFile, "-p", env.project, "up", "-d", "--no-deps", "--force-recreate", "blockbusterr")
	cmd.Env = append(os.Environ(), fmt.Sprintf("E2E_DRY_RUN=%t", dryRun))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("recreating Blockbusterr: %v: %s", err, out)
	}
	address, err := composePort("blockbusterr", 9090)
	if err != nil {
		t.Fatal(err)
	}
	env.blockbusterr = address
	if err := waitFor(time.Minute, "Blockbusterr to start", func() error {
		return blockbusterr(http.MethodGet, "/v1/activity/runs", nil, nil)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	resetLibraries(t)
	recreateBlockbusterr(t, true)
	t.Cleanup(func() { recreateBlockbusterr(t, false) })
	saveSettings(t, nil)

	for _, mode := range []string{"direct", "jellyseerr"} {
		movies := createJob(t, job{Name: "E2E dry run movies " + mode, Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: mode})
		shows := createJob(t, job{Name: "E2E dry run shows " + mode, Type: "trending", Source: "tmdb", Media: "show", Limit: 20, Mode: mode})
		for _, j := range []job{movies, shows} {
			run := runJob(t, j.ID)
			if run.Status == enums.JobRunStatusFailed || run.TotalFound == 0 {
				t.Errorf("%s dry run = %+v, want it to complete and find titles", j.Name, run)
			}
		}
	}
	if movies, shows, requests := radarrTMDBIDs(t), sonarrTVDBIDs(t), seerrRequests(t); len(movies)+len(shows)+len(requests) != 0 {
		t.Errorf("dry run changed the services: Radarr %v, Sonarr %v, %d Seerr requests", movies, shows, len(requests))
	}
}

// A release build with BLOCKBUSTERR_DRY_RUN unset: dry run set on one job, or
// for every job in Settings, must change nothing, and turning the Settings
// switch off again must let the same job deliver.
func TestJobAndSettingsDryRunChangeNothing(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	t.Cleanup(func() { saveSettings(t, map[string]string{"jobs.dry_run_present": "true", "jobs.dry_run": ""}) })

	for _, mode := range []string{"direct", "jellyseerr"} {
		trial := createJob(t, job{Name: "E2E job dry run " + mode, Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: mode, DryRun: true})
		if run := runJob(t, trial.ID); run.Status == enums.JobRunStatusFailed || run.TotalFound == 0 {
			t.Errorf("%s = %+v, want it to complete and find titles", trial.Name, run)
		}
	}
	if movies, requests := radarrTMDBIDs(t), seerrRequests(t); len(movies)+len(requests) != 0 {
		t.Fatalf("a job in dry run changed the services: Radarr %v, %d Seerr requests", movies, len(requests))
	}

	saveSettings(t, map[string]string{"jobs.dry_run_present": "true", "jobs.dry_run": "true"})
	live := createJob(t, job{Name: "E2E live job", Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: "direct"})
	if run := runJob(t, live.ID); run.Status == enums.JobRunStatusFailed || run.TotalFound == 0 {
		t.Errorf("live job under Settings dry run = %+v, want it to complete and find titles", run)
	}
	if movies := radarrTMDBIDs(t); len(movies) != 0 {
		t.Fatalf("dry run in Settings changed Radarr: %v", movies)
	}

	saveSettings(t, map[string]string{"jobs.dry_run_present": "true", "jobs.dry_run": ""})
	runJob(t, live.ID)
	if movies := radarrTMDBIDs(t); len(movies) == 0 {
		t.Fatal("with dry run off in Settings, the live job added nothing to Radarr")
	}
}
