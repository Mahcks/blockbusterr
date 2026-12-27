package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/global"
)

// Swapping the Radarr and Sonarr addresses is an easy mistake: both answer
// /api/v3/system/status, so the check must look at which app answered.
func TestValidationCatchesTheWrongAppAndARejectedKey(t *testing.T) {
	cases := []struct {
		name, service, status, answer string
		code                          int
		wantConnected                 bool
		wantError                     string
	}{
		{"radarr", "radarr", "200", `{"appName":"Radarr","version":"5.14.0"}`, 200, true, ""},
		{"radarr without app name", "radarr", "200", `{"version":"3.0.0"}`, 200, true, ""},
		{"sonarr as radarr", "radarr", "200", `{"appName":"Sonarr","version":"4.0.20"}`, 400, false, `"Sonarr", not Radarr; check the Radarr URL`},
		{"radarr as sonarr", "sonarr", "200", `{"appName":"Radarr","version":"5.14.0"}`, 400, false, `"Radarr", not Sonarr`},
		{"empty answer", "radarr", "200", `null`, 400, false, "did not answer like Radarr"},
		{"empty object", "sonarr", "200", `{}`, 400, false, "did not answer like Sonarr"},
		{"wrong key", "radarr", "401", `{"error":"Unauthorized"}`, 502, false, "Radarr rejected the API key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.status == "401" {
					w.WriteHeader(http.StatusUnauthorized)
				}
				_, _ = w.Write([]byte(tc.answer))
			}))
			defer upstream.Close()

			gctx := global.New(context.Background(), &config.Config{}, nil, "test", "test", nil)
			app := fiber.New()
			if tc.service == "radarr" {
				RegisterRadarrRoutes(NewRouteGroup(gctx), app.Group("/v1"))
			} else {
				RegisterSonarrRoutes(NewRouteGroup(gctx), app.Group("/v1"))
			}
			body := `{"url":"` + upstream.URL + `","api_key":"k"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/"+tc.service+"/validate", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			var got struct {
				Connected bool   `json:"connected"`
				Error     string `json:"error"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.code || got.Connected != tc.wantConnected {
				t.Fatalf("status %d connected %t (%q), want %d %t", resp.StatusCode, got.Connected, got.Error, tc.code, tc.wantConnected)
			}
			if !strings.Contains(got.Error, tc.wantError) {
				t.Fatalf("error %q does not mention %q", got.Error, tc.wantError)
			}
		})
	}
}
