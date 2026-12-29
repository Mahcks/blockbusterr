package routes

import (
	"testing"

	"github.com/gofiber/fiber/v2"
)

// Settings never shows saved secrets and a blank field keeps them, so the
// Remove box is the only way to clear one from the page.
func TestSettingsRemovesASavedSecretOnlyWhenAsked(t *testing.T) {
	app, cfg := newConfigSaveTestApp(t)
	cfg.Trakt.ClientSecret = "saved-secret"
	cfg.TMDB.APIKey = "saved-key"
	steps := []struct {
		name       string
		fields     map[string]string
		wantSecret string
	}{
		{"a blank field keeps the saved secret", map[string]string{"jobs.sync_interval": "1h"}, "saved-secret"},
		{"the Remove box clears it", map[string]string{"jobs.sync_interval": "1h", "trakt.client_secret.remove": "true"}, ""},
		{"a typed secret is saved", map[string]string{"jobs.sync_interval": "1h", "trakt.client_secret": "new-secret"}, "new-secret"},
		{"a typed secret wins over Remove", map[string]string{"jobs.sync_interval": "1h", "trakt.client_secret": "newer-secret", "trakt.client_secret.remove": "true"}, "newer-secret"},
	}
	for _, step := range steps {
		rec, body := postConfigSave(t, app, step.fields)
		if rec.Code != fiber.StatusOK || cfg.Trakt.ClientSecret != step.wantSecret {
			t.Fatalf("%s: status %d %v, secret %q, want %q", step.name, rec.Code, body, cfg.Trakt.ClientSecret, step.wantSecret)
		}
		if cfg.TMDB.APIKey != "saved-key" {
			t.Fatalf("%s: removing the Trakt secret changed the TMDB key to %q", step.name, cfg.TMDB.APIKey)
		}
	}
}
