//go:build e2e

package e2e

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

func TestDirectShowsAreAddedToSonarrAsConfigured(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	j := createJob(t, job{Name: "E2E trending shows", Type: "trending", Source: "tmdb", Media: "show", Limit: 20, Mode: "direct",
		RuleSetID: createRuleSet(t, "show", map[string]any{"blacklisted_networks": []string{"Netflix"}})})

	run := runJob(t, j.ID)
	entries := runActivity(t, run.ID, "show")
	added := []int{breakingBad, theOffice, chernobyl}
	want := map[int]enums.ActivityStatus{strangerThing: enums.ActivityStatusRejected}
	for _, id := range added {
		want[id] = enums.ActivityStatusAdded
	}
	if !maps.Equal(statuses(entries), want) {
		t.Fatalf("Activity Entries:\n%s", describe(entries))
	}
	if run.Status != enums.JobRunStatusCompleted || run.Added != 3 || run.Rejected != 1 || run.Failed != 0 {
		t.Errorf("Job Run = %+v, want completed with 3 added, 1 rejected", run)
	}

	slices.Sort(added)
	if got := sonarrTVDBIDs(t); !slices.Equal(got, added) {
		t.Fatalf("Sonarr has TVDB IDs %v, want %v", got, added)
	}
	for _, series := range sonarrSeriesList(t) {
		if series.QualityProfileID != env.sonarrProfile || series.RootFolderPath != "/tv" || !series.SeasonFolder || !series.Monitored {
			t.Errorf("Sonarr has %q with profile %d, root %q, season folders %v, monitored %v; want profile %d, /tv, season folders, monitored",
				series.Title, series.QualityProfileID, series.RootFolderPath, series.SeasonFolder, series.Monitored, env.sonarrProfile)
		}
		// Monitor "all": once Sonarr has loaded the episodes, all are monitored.
		if err := waitFor(2*time.Minute, series.Title+" episodes", func() error {
			monitored, total := sonarrMonitoredEpisodes(t, series.ID)
			if total == 0 || monitored != total {
				return fmt.Errorf("%d of %d episodes monitored", monitored, total)
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
	}

	rerun := runJob(t, j.ID)
	if rerun.Added != 0 || len(sonarrSeriesList(t)) != len(added) {
		t.Errorf("second run added %d; Sonarr now has %d series, want %d", rerun.Added, len(sonarrSeriesList(t)), len(added))
	}
}

// TestMonitorNoneDownloadsNothing checks that Monitor "none" leaves nothing for
// Radarr or Sonarr to download, now or when new episodes air.
func TestMonitorNoneDownloadsNothing(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	tmdbControl(t, "/_control/lists?movies=603&shows=1396")

	movies := createJob(t, job{Name: "E2E unmonitored movies", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct", Monitor: "none"})
	if run := runJob(t, movies.ID); run.Added != 1 {
		t.Fatalf("movie Job Run = %+v, want 1 added", run)
	}
	for _, movie := range radarrMovies(t) {
		if movie.Monitored {
			t.Errorf("Radarr monitors %q although the job's Monitor is none", movie.Title)
		}
	}

	shows := createJob(t, job{Name: "E2E unmonitored shows", Type: "trending", Source: "tmdb", Media: "show", Limit: 5, Mode: "direct", Monitor: "none"})
	if run := runJob(t, shows.ID); run.Added != 1 {
		t.Fatalf("show Job Run = %+v, want 1 added", run)
	}
	for _, series := range sonarrSeriesList(t) {
		if err := waitFor(2*time.Minute, series.Title+" episodes", func() error {
			if _, total := sonarrMonitoredEpisodes(t, series.ID); total == 0 {
				return fmt.Errorf("no episodes loaded yet")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		monitored, total := sonarrMonitoredEpisodes(t, series.ID)
		if monitored != 0 {
			t.Errorf("Sonarr monitors %d of %d episodes of %q although the job's Monitor is none", monitored, total, series.Title)
		}
		// A monitored series with monitorNewItems "all" grabs new seasons as they air.
		refreshed := sonarrSeriesList(t)[0]
		if refreshed.Monitored && refreshed.MonitorNewItems == "all" {
			t.Errorf("Sonarr monitors %q with new items %q: new seasons will download although Monitor is none", refreshed.Title, refreshed.MonitorNewItems)
		}
	}
}
