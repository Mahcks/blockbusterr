package routes

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/integrations"
)

func TestIntegrationErrorStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"not configured", fmt.Errorf("Radarr base URL is %w", integrations.ErrNotConfigured), fiber.StatusBadRequest},
		{"already exists", &integrations.APIError{Provider: "Radarr", StatusCode: 400, Code: "MovieExistsValidator"}, fiber.StatusConflict},
		{"upstream rejected", &integrations.APIError{Provider: "Trakt", StatusCode: 403}, fiber.StatusBadGateway},
		{"network", errors.New("dial tcp: connection refused"), fiber.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := integrationErrorStatus(tc.err); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestConfigUpdateStatus(t *testing.T) {
	if got := configUpdateStatus(fmt.Errorf("rule set %w", errNotFound)); got != fiber.StatusNotFound {
		t.Errorf("missing item: status %d, want 404", got)
	}
	if got := configUpdateStatus(errors.New("no config file path set, cannot save")); got != fiber.StatusInternalServerError {
		t.Errorf("save failure: status %d, want 500", got)
	}
}

func TestLastRunLogs(t *testing.T) {
	logs := []database.ActivityLog{{RunID: 9, Title: "a"}, {RunID: 9, Title: "b"}, {RunID: 8, Title: "c"}, {RunID: 9, Title: "d"}}
	if got := lastRunLogs(logs); len(got) != 2 || got[1].Title != "b" {
		t.Fatalf("lastRunLogs = %+v, want the two newest entries of run 9", got)
	}

	legacy := make([]database.ActivityLog, 30)
	if got := lastRunLogs(legacy); len(got) != 20 {
		t.Fatalf("legacy entries: got %d, want 20", len(got))
	}
	if got := lastRunLogs(nil); len(got) != 0 {
		t.Fatalf("empty: got %d entries", len(got))
	}
}

func TestLegacyEndpointSetsDeprecation(t *testing.T) {
	app := fiber.New()
	app.Get("/old", legacyEndpoint, func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	resp, err := app.Test(httptest.NewRequest(fiber.MethodGet, "/old", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Deprecation") != "true" {
		t.Fatalf("Deprecation header = %q", resp.Header.Get("Deprecation"))
	}
}
