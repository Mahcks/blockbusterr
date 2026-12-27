package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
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
)

// Found by fuzzing the API: a negative ?limit= sliced a result with [:-1]
// and panicked inside the request.
func TestTraktEndpointsRejectBadLimits(t *testing.T) {
	gctx := global.New(context.Background(), &config.Config{}, nil, "test", "test", nil)
	app := fiber.New()
	RegisterTraktRoutes(NewRouteGroup(gctx), app.Group("/v1"))
	for _, path := range []string{"/v1/trakt/trending/movies", "/v1/trakt/trending/shows", "/v1/trakt/popular/movies", "/v1/trakt/popular/shows", "/v1/trakt/search?query=x"} {
		for _, limit := range []string{"-1", "0", "abc", "1001", "99999999999999999999"} {
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, path+sep+"limit="+limit, nil), -1)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != fiber.StatusBadRequest {
				t.Errorf("%s limit=%s: status %d, want 400", path, limit, resp.StatusCode)
			}
		}
	}
}

func TestJellyseerrValidationReportsAnUnreachableServerAsBadGateway(t *testing.T) {
	gctx := global.New(context.Background(), &config.Config{}, nil, "test", "test", nil)
	app := fiber.New()
	NewRouteGroup(gctx).RegisterJellyseerrRoutes(app.Group("/v1"))
	// A port that was just closed refuses connections at once.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	_ = listener.Close()
	body, _ := json.Marshal(map[string]string{"url": closed, "api_key": "key"})
	req := httptest.NewRequest(http.MethodPost, "/v1/jellyseerr/validate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusBadGateway {
		t.Fatalf("status %d, want 502 like Radarr and Sonarr", resp.StatusCode)
	}
}

func TestAddAnywayReportsMissingSetupAsBadRequest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mode   string
		tmdbID int
	}{
		{"Radarr not configured", "direct", 603},
		{"Seerr not configured", "jellyseerr", 603},
		{"entry without a TMDB ID", "direct", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := database.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			cfg := &config.Config{}
			cfg.Jobs.Mode = tc.mode
			if tc.tmdbID == 0 {
				cfg.Radarr.URL, cfg.Radarr.APIKey = "http://127.0.0.1:1", "key"
			}
			app := fiber.New()
			RegisterActivityRoutes(app.Group("/v1"), global.New(context.Background(), cfg, db, "test", "test", nil))
			if err := db.LogActivity(database.ActivityLog{Timestamp: time.Now(), JobType: "test", MediaType: "movie", Title: "The Matrix", TMDBID: tc.tmdbID, Status: "rejected"}); err != nil {
				t.Fatal(err)
			}
			logs, err := db.GetRecentActivityFiltered(1, "", "", "", "")
			if err != nil || len(logs) != 1 {
				t.Fatalf("logs=%v err=%v", logs, err)
			}
			resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/v1/activity/"+strconv.Itoa(int(logs[0].ID))+"/add-anyway", nil), -1)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != fiber.StatusBadRequest {
				t.Fatalf("status %d, want 400", resp.StatusCode)
			}
		})
	}
}

func TestJobNamesHaveAMaximumLengthOnlyWhenEdited(t *testing.T) {
	long := config.DynamicJob{Name: strings.Repeat("a", maxJobNameLength+1)}
	if err := validateJobEdit(long); err == nil {
		t.Fatal("accepted an overlong job name")
	}
	if err := validateJobEdit(config.DynamicJob{Name: strings.Repeat("é", maxJobNameLength)}); err != nil {
		t.Fatalf("rejected a %d-character name: %v", maxJobNameLength, err)
	}
}

func TestAddAnywayThroughSeerrIsRecordedAsRequested(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1,"status":1}`))
	}))
	defer upstream.Close()
	db, err := database.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := &config.Config{}
	cfg.Jobs.Mode = "jellyseerr"
	cfg.Jellyseerr.URL, cfg.Jellyseerr.APIKey = upstream.URL, "key"
	app := fiber.New()
	RegisterActivityRoutes(app.Group("/v1"), global.New(context.Background(), cfg, db, "test", "test", nil))
	if err := db.LogActivity(database.ActivityLog{Timestamp: time.Now(), JobType: "test", MediaType: "movie", Title: "The Matrix", TMDBID: 603, Status: "rejected"}); err != nil {
		t.Fatal(err)
	}
	logs, _ := db.GetRecentActivityFiltered(1, "", "", "", "")
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/v1/activity/"+strconv.Itoa(int(logs[0].ID))+"/add-anyway", nil), -1)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status=%v err=%v", resp.StatusCode, err)
	}
	entry, err := db.GetActivityLogByID(logs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Status != "requested" {
		t.Fatalf("status = %q, want requested", entry.Status)
	}
}
