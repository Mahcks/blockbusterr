package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/global"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

// Overriding a rejected title that Seerr already has a request for, or that
// Radarr already has, showed "request failed with status 409" as an error.
func TestAddAnywaySaysWhenTheTitleIsAlreadyThere(t *testing.T) {
	cases := []struct {
		name, mode, wantNote, wantMessage string
		answer                            func(w http.ResponseWriter, r *http.Request)
	}{
		{"seerr already requested", "jellyseerr", "Already requested", "The Matrix is already requested in Jellyseerr / Seerr",
			func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"message":"Request for this media already exists."}`))
			}},
		{"radarr already has it", "direct", "Already in Radarr", "The Matrix is already in Radarr",
			func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`[{"title":"The Matrix","tmdbId":603,"year":1999}]`))
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`[{"propertyName":"TmdbId","errorMessage":"This movie has already been added","errorCode":"MovieExistsValidator"}]`))
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				tc.answer(w, r)
			}))
			defer upstream.Close()
			db, err := database.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			cfg := &config.Config{}
			cfg.Jobs.Mode = tc.mode
			cfg.Jellyseerr.URL, cfg.Jellyseerr.APIKey = upstream.URL, "key"
			cfg.Radarr.URL, cfg.Radarr.APIKey = upstream.URL, "key"
			app := fiber.New()
			RegisterActivityRoutes(app.Group("/v1"), global.New(context.Background(), cfg, db, "test", "test", nil))
			if err := db.LogActivity(database.ActivityLog{Timestamp: time.Now(), JobType: "test", MediaType: string(enums.MediaTypeMovie), Title: "The Matrix", TMDBID: 603, Status: string(enums.ActivityStatusRejected)}); err != nil {
				t.Fatal(err)
			}
			logs, _ := db.GetRecentActivityFiltered(1, "", "", "", "")
			resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/v1/activity/"+strconv.Itoa(int(logs[0].ID))+"/add-anyway", nil), -1)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			var body struct {
				Message, Error string
			}
			_ = json.NewDecoder(resp.Body).Decode(&body)
			if resp.StatusCode != fiber.StatusOK || !strings.Contains(body.Message, tc.wantMessage) {
				t.Fatalf("status %d message %q error %q, want 200 %q", resp.StatusCode, body.Message, body.Error, tc.wantMessage)
			}
			entry, err := db.GetActivityLogByID(logs[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if entry.Status != string(enums.ActivityStatusSkipped) || entry.Message != tc.wantNote {
				t.Fatalf("entry = %q %q, want skipped %q", entry.Status, entry.Message, tc.wantNote)
			}
		})
	}
}
