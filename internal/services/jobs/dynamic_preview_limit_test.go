package jobs

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/integrations"
)

// TestPreviewAppliesDeliveryLimits checks that the preview stops where the run
// would: past the job's or the global delivery limit, titles are skipped.
func TestPreviewAppliesDeliveryLimits(t *testing.T) {
	radarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(radarr.Close)
	movies := func() []integrations.Movie {
		result := []integrations.Movie{}
		for id := 1; id <= 4; id++ {
			result = append(result, integrations.Movie{Title: "Movie", Year: 2020, Rating: 8, Votes: 1000, IDs: integrations.IDs{TMDB: id}})
		}
		return result
	}

	for name, tc := range map[string]struct {
		jobLimit, globalLimit, want int
		reason                      string
	}{
		"job limit":    {jobLimit: 2, want: 2, reason: "Job delivery limit reached"},
		"global limit": {globalLimit: 1, want: 1, reason: "Global delivery limit reached"},
		"no limit":     {want: 4},
	} {
		t.Run(name, func(t *testing.T) {
			db, err := database.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			cfg := &config.Config{}
			cfg.Radarr.URL = radarr.URL
			cfg.Jobs.GlobalLimitMovies = tc.globalLimit
			job := config.DynamicJob{ID: "limited", Mode: "direct", DeliveryLimit: tc.jobLimit}
			response := PreviewResponse{}
			if err := previewMovies(t.Context(), cfg, db, job, movies(), &response); err != nil {
				t.Fatal(err)
			}
			if response.WillAdd != tc.want || response.AlreadyExists != 4-tc.want {
				t.Fatalf("will add %d, skipped %d; want %d and %d", response.WillAdd, response.AlreadyExists, tc.want, 4-tc.want)
			}
			for index, item := range response.Items {
				skipped := index >= tc.want
				if item.AlreadyExists != skipped || (skipped && !strings.Contains(item.DecisionReason, tc.reason)) {
					t.Errorf("item %d: skipped %v, reason %q", index, item.AlreadyExists, item.DecisionReason)
				}
			}
			if count, err := db.CountDeliveriesSince("movie", time.Now().AddDate(-1, 0, 0)); err != nil || count != 0 {
				t.Fatalf("preview reserved %d deliveries (err %v); it must reserve none", count, err)
			}
		})
	}
}
