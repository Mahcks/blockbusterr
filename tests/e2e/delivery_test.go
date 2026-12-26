//go:build e2e

package e2e

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

func TestDeliveryLimitCapsAdditions(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	j := createJob(t, job{Name: "E2E limited movies", Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: "direct", DeliveryLimit: 2})

	run := runJob(t, j.ID)
	if run.Added != 2 || len(radarrMovies(t)) != 2 {
		t.Errorf("Job Run added %d and Radarr has %d movies, want both 2 (delivery limit)", run.Added, len(radarrMovies(t)))
	}
	if run.Status != enums.JobRunStatusCompleted || run.Failed != 0 {
		t.Errorf("Job Run = %+v, want completed without failures", run)
	}
}

// TestRepeatPolicyKeepsRemovedTitlesAway checks that a title someone removed
// from Radarr isn't added straight back while its repeat window lasts, and is
// when the job allows immediate repeats.
func TestRepeatPolicyKeepsRemovedTitlesAway(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	tmdbControl(t, "/_control/lists?movies=194")
	cautious := createJob(t, job{Name: "E2E 90-day repeats", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct", RepeatPolicy: "90_days"})
	if run := runJob(t, cautious.ID); run.Added != 1 {
		t.Fatalf("first Job Run = %+v, want 1 added", run)
	}

	resetLibraries(t) // As if the user deleted the movie in Radarr.
	tmdbControl(t, "/_control/lists?movies=194")
	run := runJob(t, cautious.ID)
	entry := runActivity(t, run.ID, "movie")[amelie]
	if entry.Status != enums.ActivityStatusSkipped || len(radarrMovies(t)) != 0 {
		t.Errorf("rerun logged %s (%s) and Radarr has %d movies; want skipped and none", entry.Status, entry.Message, len(radarrMovies(t)))
	}

	eager := createJob(t, job{Name: "E2E immediate repeats", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct", RepeatPolicy: "immediate"})
	if run := runJob(t, eager.ID); run.Added != 1 || !slices.Equal(radarrTMDBIDs(t), []int{amelie}) {
		t.Errorf("immediate-repeat Job Run = %+v, Radarr has %v; want Amélie added again", run, radarrTMDBIDs(t))
	}
}

func TestRadarrOutageFailsTheRunAndRecovers(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	tmdbControl(t, "/_control/lists?movies=603,27205")
	j := createJob(t, job{Name: "E2E outage", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct"})

	if err := compose("stop", "radarr"); err != nil {
		t.Fatal(err)
	}
	restarted := false
	restart := func() {
		if restarted {
			return
		}
		restarted = true
		if err := compose("start", "radarr"); err != nil {
			t.Fatal(err)
		}
		// Docker publishes a restarted container on a new host port.
		address, err := composePort("radarr", 7878)
		if err != nil {
			t.Fatal(err)
		}
		env.radarr = address
		if err := waitFor(2*time.Minute, "Radarr to come back", func() error {
			return do(httpClient, http.MethodGet, env.radarr+"/api/v3/system/status", map[string]string{"X-Api-Key": radarrKey}, nil, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(restart)

	down := runJob(t, j.ID)
	if down.Status != enums.JobRunStatusFailed && down.Failed == 0 {
		t.Errorf("with Radarr stopped, Job Run = %+v; want it failed or its titles marked failed", down)
	}
	if down.Added != 0 {
		t.Errorf("with Radarr stopped, Job Run reports %d added", down.Added)
	}
	// Blockbusterr itself keeps serving.
	if err := blockbusterr(http.MethodGet, "/v1/activity/runs", nil, nil); err != nil {
		t.Fatalf("Blockbusterr stopped answering while Radarr was down: %v", err)
	}

	restart()
	up := runJob(t, j.ID)
	if up.Status != enums.JobRunStatusCompleted || up.Added != 2 {
		t.Errorf("after Radarr came back, Job Run = %+v; want completed with 2 added", up)
	}
}

func TestWrongRadarrKeyIsReportedClearly(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, map[string]string{"radarr.api_key": "wrongkey0000000000000000000000000"})
	t.Cleanup(func() { saveSettings(t, nil) })
	tmdbControl(t, "/_control/lists?movies=603")
	j := createJob(t, job{Name: "E2E wrong key", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct"})

	run := runJob(t, j.ID)
	if run.Added != 0 || len(radarrMovies(t)) != 0 {
		t.Fatalf("with a wrong key, Job Run = %+v and Radarr has %d movies", run, len(radarrMovies(t)))
	}
	if run.Status != enums.JobRunStatusFailed && run.Failed == 0 {
		t.Fatalf("with a wrong key, Job Run = %+v; want it failed or its titles marked failed", run)
	}
	message := strings.ToLower(run.ErrorMessage)
	for _, entry := range runActivity(t, run.ID, "movie") {
		message += " " + strings.ToLower(entry.Message)
	}
	if !strings.Contains(message, "401") && !strings.Contains(message, "unauthorized") && !strings.Contains(message, "api key") {
		t.Errorf("nothing tells the user the key is wrong; run error %q, entries %v", run.ErrorMessage, describe(runActivity(t, run.ID, "movie")))
	}
}

// TestOneFailedCertificationLookupDoesNotFailTheRun covers the fix in #85: one
// title's TMDB details failing must not stop the others.
func TestOneFailedCertificationLookupDoesNotFailTheRun(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	tmdbControl(t, "/_control/lists?movies=603,862,27205")
	tmdbControl(t, "/_control/fail?movie=862&status=503")
	j := createJob(t, job{Name: "E2E certification outage", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct",
		RuleSetID: createRuleSet(t, "movie", map[string]any{"certification_country": "US", "blocked_certifications": []string{"NC-17"}, "unknown_certification": "allow"})})

	run := runJob(t, j.ID)
	if run.Status != enums.JobRunStatusCompleted {
		t.Fatalf("Job Run = %+v; one failed lookup must not fail the run", run)
	}
	// Toy Story's certification is unknown and the rules allow unknown ones.
	if got := radarrTMDBIDs(t); !slices.Equal(got, []int{theMatrix, toyStory, inception}) {
		t.Errorf("Radarr has %v, want all three", got)
	}
}
