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

// Seerr request statuses.
const (
	seerrApproved = 2
)

func TestSeerrModeRequestsMoviesAndSeerrDeliversThem(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	tmdbControl(t, "/_control/lists?movies=603,27205,694")
	j := createJob(t, job{Name: "E2E requested movies", Type: "trending", Source: "tmdb", Media: "movie", Limit: 10, Mode: "jellyseerr",
		RuleSetID: createRuleSet(t, "movie", movieRules)})

	run := runJob(t, j.ID)
	entries := runActivity(t, run.ID, "movie")
	want := map[int]enums.ActivityStatus{theMatrix: enums.ActivityStatusRequested, inception: enums.ActivityStatusRequested, theShining: enums.ActivityStatusRejected}
	if !maps.Equal(statuses(entries), want) {
		t.Fatalf("Activity Entries:\n%s", describe(entries))
	}
	if run.Status != enums.JobRunStatusCompleted || run.Requested != 2 || run.Added != 0 {
		t.Errorf("Job Run = %+v, want completed with 2 requested", run)
	}

	requested := []int{}
	for _, request := range seerrRequests(t) {
		requested = append(requested, request.Media.TmdbID)
		if request.Type != "movie" || request.Status != seerrApproved {
			t.Errorf("Seerr request for %d has type %q, status %d; want an approved movie request", request.Media.TmdbID, request.Type, request.Status)
		}
	}
	slices.Sort(requested)
	if wantIDs := []int{theMatrix, inception}; !slices.Equal(requested, wantIDs) {
		t.Fatalf("Seerr has requests for %v, want %v", requested, wantIDs)
	}
	// Approved requests reach Radarr through Seerr, not through Blockbusterr.
	if err := waitFor(2*time.Minute, "Seerr to send the movies to Radarr", func() error {
		if got := radarrTMDBIDs(t); !slices.Equal(got, []int{theMatrix, inception}) {
			return fmt.Errorf("Radarr has %v", got)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}

	// Asking again doesn't create duplicate requests.
	rerun := runJob(t, j.ID)
	if rerun.Requested != 0 || len(seerrRequests(t)) != 2 {
		t.Errorf("second run requested %d; Seerr has %d requests, want 2", rerun.Requested, len(seerrRequests(t)))
	}
}

func TestSeerrModeRequestsShows(t *testing.T) {
	resetLibraries(t)
	saveSettings(t, nil)
	tmdbControl(t, "/_control/lists?shows=87108,2316")
	j := createJob(t, job{Name: "E2E requested shows", Type: "trending", Source: "tmdb", Media: "show", Limit: 10, Mode: "jellyseerr"})

	run := runJob(t, j.ID)
	entries := runActivity(t, run.ID, "show")
	want := map[int]enums.ActivityStatus{chernobyl: enums.ActivityStatusRequested, theOffice: enums.ActivityStatusRequested}
	if !maps.Equal(statuses(entries), want) {
		t.Fatalf("Activity Entries:\n%s", describe(entries))
	}
	if err := waitFor(2*time.Minute, "Seerr to send the shows to Sonarr", func() error {
		if got := sonarrTVDBIDs(t); !slices.Equal(got, []int{theOffice, chernobyl}) {
			return fmt.Errorf("Sonarr has %v", got)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	for _, request := range seerrRequests(t) {
		if request.Type != "tv" || request.Status != seerrApproved {
			t.Errorf("Seerr request for %d has type %q, status %d; want an approved tv request", request.Media.TmdbID, request.Type, request.Status)
		}
	}
}
