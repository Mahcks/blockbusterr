package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/integrations"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

// Exhaust this bounded cross-product, including a database reopen between runs.
// The destination deliberately forgets its library: repeat protection must survive
// through our delivery memory even when a user removes a title downstream.
func TestDeliveryCombinations(t *testing.T) {
	for _, mode := range []string{"direct", "jellyseerr"} {
		for _, media := range []string{"movie", "show"} {
			for _, globalCap := range []int{0, 1, 3} {
				for _, jobCap := range []int{0, 1, 2} {
					for _, repeat := range []enums.RepeatPolicy{enums.RepeatPolicyImmediate, enums.RepeatPolicyNever} {
						t.Run(fmt.Sprintf("%s/%s/global=%d/job=%d/repeat=%s", mode, media, globalCap, jobCap, repeat), func(t *testing.T) {
							dir := t.TempDir()
							var mu sync.Mutex
							var delivered []int
							server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
								w.Header().Set("Content-Type", "application/json")
								if r.Method == http.MethodPost {
									var body struct {
										TMDB    int    `json:"tmdbId"`
										TVDB    int    `json:"tvdbId"`
										MediaID int    `json:"mediaId"`
										Profile int    `json:"qualityProfileId"`
										Root    string `json:"rootFolderPath"`
									}
									if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
										t.Error(err)
										w.WriteHeader(400)
										return
									}
									id := body.MediaID
									if mode == "direct" {
										id = body.TMDB
										if media == "show" {
											id = body.TVDB
										}
										if body.Profile != 7 || body.Root != "/media" {
											t.Errorf("destination settings lost: %+v", body)
										}
									}
									if id < 1 || id > 2 {
										t.Errorf("unexpected delivered ID: %d", id)
									}
									mu.Lock()
									delivered = append(delivered, id)
									mu.Unlock()
									w.WriteHeader(http.StatusCreated)
									_, _ = fmt.Fprintf(w, `{"id":1,"tmdbId":%d,"tvdbId":%d}`, id, id)
									return
								}
								switch r.URL.Path {
								case "/api/v3/movie", "/api/v3/series":
									_, _ = w.Write([]byte("[]"))
								case "/api/v3/series/lookup":
									id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Query().Get("term"), "tvdb:"))
									_, _ = fmt.Fprintf(w, `[{"title":"Test","tvdbId":%d}]`, id)
								default:
									if !strings.HasPrefix(r.URL.Path, "/api/v1/movie/") && !strings.HasPrefix(r.URL.Path, "/api/v1/tv/") {
										t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
									}
									_, _ = w.Write([]byte("{}"))
								}
							}))
							defer server.Close()
							cfg := &config.Config{}
							cfg.Simkl.ClientID = "test"
							cfg.Filters.Movies.MinRating = 7
							cfg.Filters.Shows.MinRating = 7
							cfg.Radarr.URL, cfg.Sonarr.URL, cfg.Jellyseerr.URL = server.URL, server.URL, server.URL
							cfg.Radarr.QualityProfile, cfg.Sonarr.QualityProfile = 7, 7
							cfg.Radarr.RootFolder, cfg.Sonarr.RootFolder = "/media", "/media"
							cfg.Jellyseerr.APIKey = "test"
							cfg.Jobs.GlobalLimitMovies, cfg.Jobs.GlobalLimitShows = globalCap, globalCap
							job := JobConfig{JobID: "matrix", JobName: "Matrix", Mode: mode, Source: "simkl", MediaType: media, Limit: 3, DeliveryLimit: jobCap, RepeatPolicy: string(repeat)}
							wantTotal := 0
							for run := range 2 {
								db, err := database.New(dir)
								if err != nil {
									t.Fatal(err)
								}
								movies := []integrations.Movie{}
								shows := []integrations.Show{}
								for id := 1; id <= 3; id++ {
									movies = append(movies, integrations.Movie{Title: "Test", Rating: float64(9 - id), IDs: integrations.IDs{TMDB: id}})
									shows = append(shows, integrations.Show{Title: "Test", Rating: float64(9 - id), IDs: integrations.IDs{TMDB: id, TVDB: id}})
								}
								if media == "movie" {
									err = (&MovieJobExecutor{Config: cfg, Database: db}).Execute(t.Context(), job, func(context.Context, *DiscoveryClient, int, string) ([]integrations.Movie, error) { return movies, nil })
								} else {
									err = (&ShowJobExecutor{Config: cfg, Database: db}).Execute(t.Context(), job, func(context.Context, *DiscoveryClient, int, string) ([]integrations.Show, error) { return shows, nil })
								}
								available := 2
								if repeat == enums.RepeatPolicyNever {
									available -= wantTotal
								}
								if jobCap > 0 {
									available = min(available, jobCap)
								}
								if globalCap > 0 {
									available = min(available, globalCap-wantTotal)
								}
								wantTotal += available
								usage, usageErr := db.CountDeliveriesSince(media, time.Now().Add(-time.Hour))
								runs, runsErr := db.GetRecentJobRuns(10, "")
								if runsErr != nil || len(runs) != run+1 {
									t.Errorf("Job Runs missing: %v (%v)", runs, runsErr)
								}
								if len(runs) > 0 && (runs[0].Status != string(enums.JobRunStatusCompleted) || runs[0].Rejected != 1 || runs[0].Added+runs[0].Requested != available) {
									t.Errorf("incorrect latest Job Run: %+v", runs[0])
								}
								closeErr := db.Close()
								if err != nil || usageErr != nil || closeErr != nil {
									t.Fatalf("execution=%v usage=%v close=%v", err, usageErr, closeErr)
								}
								mu.Lock()
								got := append([]int(nil), delivered...)
								mu.Unlock()
								if len(got) != wantTotal || usage != wantTotal {
									t.Fatalf("run %d: delivered=%v usage=%d want=%d", run, got, usage, wantTotal)
								}
								if repeat == enums.RepeatPolicyNever {
									seen := map[int]bool{}
									for _, id := range got {
										if seen[id] {
											t.Fatalf("redelivered %d after restart: %v", id, got)
										}
										seen[id] = true
									}
								}
							}
						})
					}
				}
			}
		}
	}
}
