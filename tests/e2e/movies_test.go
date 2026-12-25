//go:build e2e

package e2e

import (
	"maps"
	"slices"
	"testing"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

// Fake TMDB catalog IDs (tests/e2e/faketmdb).
const (
	theMatrix     = 603
	inception     = 27205
	toyStory      = 862
	theShining    = 694 // horror
	starWars      = 11  // rated 3.1 by the fake
	fellowship    = 120
	spiritedAway  = 129 // Japanese
	interstellar  = 157336
	amelie        = 194   // not in the default lists
	breakingBad   = 81189 // TVDB IDs, as Sonarr knows them
	theOffice     = 73244
	chernobyl     = 360893
	strangerThing = 305288 // Netflix
)

// movieRules rejects The Shining (horror) and Star Wars (rating 3.1).
var movieRules = map[string]any{"min_rating": 5.0, "blacklisted_genres": []string{"horror"}}

func TestDirectMoviesAreAddedToRadarrAsConfigured(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	j := createJob(t, job{Name: "E2E trending movies", Type: "trending", Source: "tmdb", Media: "movie", Limit: 20,
		Mode: "direct", MinAvailability: "inCinemas", RuleSetID: createRuleSet(t, "movie", movieRules)})

	run := runJob(t, j.ID)
	entries := runActivity(t, run.ID, "movie")
	added := []int{theMatrix, inception, toyStory, fellowship, spiritedAway, interstellar}
	want := map[int]enums.ActivityStatus{theShining: enums.ActivityStatusRejected, starWars: enums.ActivityStatusRejected}
	for _, id := range added {
		want[id] = enums.ActivityStatusAdded
	}
	if !maps.Equal(statuses(entries), want) {
		t.Fatalf("Activity Entries:\n%s", describe(entries))
	}
	if run.Status != enums.JobRunStatusCompleted || run.TotalFound != 8 || run.Added != 6 || run.Rejected != 2 || run.Failed != 0 {
		t.Errorf("Job Run = %+v, want completed with 8 found, 6 added, 2 rejected", run)
	}

	movies := radarrMovies(t)
	got := []int{}
	for _, movie := range movies {
		got = append(got, movie.TmdbID)
		if movie.QualityProfileID != env.radarrProfile || movie.RootFolderPath != "/movies" || !movie.Monitored || movie.MinimumAvailability != "inCinemas" {
			t.Errorf("Radarr has %q with profile %d, root %q, monitored %v, availability %q; want profile %d, /movies, monitored, inCinemas",
				movie.Title, movie.QualityProfileID, movie.RootFolderPath, movie.Monitored, movie.MinimumAvailability, env.radarrProfile)
		}
	}
	slices.Sort(got)
	slices.Sort(added)
	if !slices.Equal(got, added) {
		t.Errorf("Radarr has TMDB IDs %v, want %v", got, added)
	}

	// Running again finds everything already in Radarr: nothing is added twice.
	rerun := runJob(t, j.ID)
	for id, entry := range runActivity(t, rerun.ID, "movie") {
		if slices.Contains(added, id) && entry.Status != enums.ActivityStatusSkipped {
			t.Errorf("second run logged %q as %s (%s), want skipped", entry.Title, entry.Status, entry.Message)
		}
	}
	if rerun.Added != 0 || len(radarrMovies(t)) != len(added) {
		t.Errorf("second run added %d; Radarr now has %d movies, want %d", rerun.Added, len(radarrMovies(t)), len(added))
	}
}
