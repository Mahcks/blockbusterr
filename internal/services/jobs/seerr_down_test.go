package jobs

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/integrations"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

// runSeerrJob requests three titles through Jellyseerr / Seerr at url and
// returns the Activity Entries the run left, and the error that decides
// whether Job Runs records the run as failed.
func runSeerrJob(t *testing.T, url, media string, dryRun bool) ([]database.ActivityLog, error) {
	t.Helper()
	db, err := database.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := &config.Config{}
	cfg.Jellyseerr.URL, cfg.Jellyseerr.APIKey = url, "test"
	job := JobConfig{JobID: "seerr", JobName: "Seerr", Mode: "jellyseerr"}
	var runErr error
	ids := []integrations.IDs{{TMDB: 1, TVDB: 1}, {TMDB: 2, TVDB: 2}, {TMDB: 3, TVDB: 3}}
	if media == "movie" {
		movies := make([]integrations.Movie, len(ids))
		for i, id := range ids {
			movies[i] = integrations.Movie{Title: "Movie", IDs: id}
		}
		runErr = (&MovieJobExecutor{Config: cfg, Database: db, DryRun: dryRun}).executeMoviesJellyseerr(t.Context(), job, movies, nil)
	} else {
		shows := make([]integrations.Show, len(ids))
		for i, id := range ids {
			shows[i] = integrations.Show{Title: "Show", IDs: id}
		}
		runErr = (&ShowJobExecutor{Config: cfg, Database: db, DryRun: dryRun}).executeShowsJellyseerr(t.Context(), job, shows, nil)
	}
	logs, err := db.GetRecentActivityFiltered(100, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return logs, runErr
}

// requireRunFailed checks the run itself is reported as failed, not completed.
func requireRunFailed(t *testing.T, err error, media, reason string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), "Requests stopped: ") || !strings.Contains(err.Error(), reason) {
		t.Fatalf("%s: run error %v, want the run marked failed with %q", media, err, reason)
	}
}

func requireAllFailed(t *testing.T, logs []database.ActivityLog, reason string) {
	t.Helper()
	if len(logs) != 3 {
		t.Fatalf("%d Activity Entries, want 3: %+v", len(logs), logs)
	}
	for _, log := range logs {
		if log.Status != string(enums.ActivityStatusFailed) || !strings.Contains(log.Message, reason) {
			t.Fatalf("entry %q %q, want failed with %q", log.Status, log.Message, reason)
		}
	}
}

// A stopped Seerr made every title wait out the 30-second timeout, and a dry
// run then reported each one as "would request".
func TestUnreachableSeerrFailsTheRunWithoutWaitingOnEveryTitle(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	_ = listener.Close()
	for _, media := range []string{"movie", "show"} {
		for _, dryRun := range []bool{true, false} {
			started := time.Now()
			logs, runErr := runSeerrJob(t, closed, media, dryRun)
			requireAllFailed(t, logs, "could not be reached")
			requireRunFailed(t, runErr, media, "could not be reached")
			if elapsed := time.Since(started); elapsed > 10*time.Second {
				t.Fatalf("%s dry run %t took %s", media, dryRun, elapsed)
			}
		}
	}
}

func TestSeerrRejectingTheKeyIsAskedOnce(t *testing.T) {
	for _, media := range []string{"movie", "show"} {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		}))
		logs, runErr := runSeerrJob(t, server.URL, media, false)
		server.Close()
		requireAllFailed(t, logs, "rejected the API key")
		requireRunFailed(t, runErr, media, "rejected the API key")
		if requests.Load() != 1 {
			t.Fatalf("%s: %d requests to Seerr, want 1", media, requests.Load())
		}
	}
}

// One failed status check, such as a 500, is not a reason to give up on the run.
func TestOneFailedSeerrCheckStillRequestsEveryTitle(t *testing.T) {
	for _, media := range []string{"movie", "show"} {
		var posts atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				posts.Add(1)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":1}`))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		_, runErr := runSeerrJob(t, server.URL, media, false)
		server.Close()
		if runErr != nil {
			t.Fatalf("%s: one failed check failed the whole run: %v", media, runErr)
		}
		if posts.Load() != 3 {
			t.Fatalf("%s: %d requests made, want 3", media, posts.Load())
		}
	}
}
