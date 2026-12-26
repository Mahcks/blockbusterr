//go:build e2e

package e2e

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

type previewItem struct {
	Title         string `json:"title"`
	TMDBID        int    `json:"tmdb_id"`
	TVDBID        int    `json:"tvdb_id"`
	AlreadyExists bool   `json:"already_exists"`
	RepeatBlocked bool   `json:"repeat_blocked"`
	FilteredOut   bool   `json:"filtered_out"`
	FilterReason  string `json:"filter_reason"`
}

type preview struct {
	TotalFound int           `json:"total_found"`
	WillAdd    int           `json:"will_add"`
	Items      []previewItem `json:"items"`
}

func previewJob(t *testing.T, jobID string) preview {
	t.Helper()
	var result preview
	if err := blockbusterr(http.MethodPost, "/v1/jobs/"+jobID+"/preview", nil, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// predicted is what a preview says a run will do with each title, in Activity
// Entry terms.
func predicted(p preview, media string, deliver enums.ActivityStatus) map[int]enums.ActivityStatus {
	result := map[int]enums.ActivityStatus{}
	for _, item := range p.Items {
		id := item.TMDBID
		if media == "show" {
			id = item.TVDBID
		}
		switch {
		case item.FilteredOut:
			result[id] = enums.ActivityStatusRejected
		case item.AlreadyExists, item.RepeatBlocked:
			result[id] = enums.ActivityStatusSkipped
		default:
			result[id] = deliver
		}
	}
	return result
}

func diff(want, got map[int]enums.ActivityStatus) string {
	ids := slices.Sorted(maps.Keys(want))
	for id := range got {
		if _, ok := want[id]; !ok {
			ids = append(ids, id)
		}
	}
	lines := ""
	for _, id := range ids {
		if want[id] != got[id] {
			lines += fmt.Sprintf("\n  %d: preview %q, run %q", id, want[id], got[id])
		}
	}
	return lines
}

// TestPreviewMatchesTheRun checks that what a job's preview shows is what the
// job then does, title by title, and that previewing changes nothing.
func TestPreviewMatchesTheRun(t *testing.T) {
	cases := []struct {
		name    string
		media   string
		job     job
		rules   map[string]any
		prepare func(t *testing.T)
	}{
		{name: "movie rules", media: "movie", rules: movieRules,
			job: job{Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: "direct"}},
		{name: "show rules", media: "show", rules: map[string]any{"blacklisted_networks": []string{"Netflix"}},
			job: job{Type: "popular", Source: "tmdb", Media: "show", Limit: 20, Mode: "direct"}},
		{name: "already in Radarr", media: "movie",
			job: job{Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: "direct"},
			prepare: func(t *testing.T) {
				tmdbControl(t, "/_control/lists?movies=603")
				seed := createJob(t, job{Name: "E2E seed", Type: "trending", Source: "tmdb", Media: "movie", Limit: 5, Mode: "direct"})
				runJob(t, seed.ID)
				tmdbControl(t, "/_control/lists?movies=603,27205,862")
			}},
		{name: "delivery limit", media: "movie",
			job: job{Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: "direct", DeliveryLimit: 2}},
		{name: "Seerr mode", media: "movie", rules: movieRules,
			job:     job{Type: "popular", Source: "tmdb", Media: "movie", Limit: 20, Mode: "jellyseerr"},
			prepare: func(t *testing.T) { tmdbControl(t, "/_control/lists?movies=603,27205,694") }},
		{name: "failed lookup", media: "movie",
			rules: map[string]any{"certification_country": "US", "blocked_certifications": []string{"R"}, "unknown_certification": "reject"},
			job:   job{Type: "trending", Source: "tmdb", Media: "movie", Limit: 20, Mode: "direct"},
			prepare: func(t *testing.T) {
				tmdbControl(t, "/_control/lists?movies=603,862,27205")
				tmdbControl(t, "/_control/fail?movie=27205&status=503")
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetLibraries(t)
			saveSettings(t, nil)
			if tc.prepare != nil {
				tc.prepare(t)
			}
			j := tc.job
			j.Name = "E2E preview " + tc.name
			if tc.rules != nil {
				j.RuleSetID = createRuleSet(t, tc.media, tc.rules)
			}
			j = createJob(t, j)
			deliver := enums.ActivityStatusAdded
			if j.Mode == "jellyseerr" {
				deliver = enums.ActivityStatusRequested
			}

			beforeMovies, beforeShows, beforeRequests := radarrTMDBIDs(t), sonarrTVDBIDs(t), len(seerrRequests(t))
			p := previewJob(t, j.ID)
			if !slices.Equal(radarrTMDBIDs(t), beforeMovies) || !slices.Equal(sonarrTVDBIDs(t), beforeShows) || len(seerrRequests(t)) != beforeRequests {
				t.Fatal("previewing changed Radarr, Sonarr or Seerr")
			}

			run := runJob(t, j.ID)
			got := statuses(runActivity(t, run.ID, tc.media))
			want := predicted(p, tc.media, deliver)
			if tc.job.DeliveryLimit > 0 {
				delivered := 0
				for _, status := range got {
					if status == deliver {
						delivered++
					}
				}
				if p.WillAdd != delivered {
					t.Errorf("preview says %d will be delivered; the run delivered %d (delivery limit %d)", p.WillAdd, delivered, tc.job.DeliveryLimit)
				}
				return // Which titles fill the limit is covered by TestDeliveryLimitCapsAdditions.
			}
			if !maps.Equal(want, got) {
				t.Errorf("preview and run disagree:%s", diff(want, got))
			}
		})
	}
}
