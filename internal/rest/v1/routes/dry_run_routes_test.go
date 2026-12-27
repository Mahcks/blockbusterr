package routes

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/mahcks/blockbusterr/internal/global"
)

func TestSettingsDryRunOnlyChangesWhenTheFormShowsIt(t *testing.T) {
	app, cfg := newConfigSaveTestApp(t)
	cfg.Jobs.DryRun = true
	steps := []struct {
		name   string
		fields map[string]string
		want   bool
	}{
		{"a form without the switch keeps it on", map[string]string{"jobs.sync_interval": "1h"}, true},
		{"unchecked turns it off", map[string]string{"jobs.sync_interval": "1h", "jobs.dry_run_present": "true"}, false},
		{"checked turns it on", map[string]string{"jobs.sync_interval": "1h", "jobs.dry_run_present": "true", "jobs.dry_run": "true"}, true},
	}
	for _, step := range steps {
		rec, body := postConfigSave(t, app, step.fields)
		if rec.Code != fiber.StatusOK || cfg.Jobs.DryRun != step.want {
			t.Fatalf("%s: status %d %v, dry run %t", step.name, rec.Code, body, cfg.Jobs.DryRun)
		}
	}
}

func TestJobDryRunSurvivesUpdatesThatLeaveItOut(t *testing.T) {
	cfg := portableTestConfig(t)
	cfg.Jobs.SyncInterval = "1h"
	cfg.Jobs.List[0].DryRun = true
	ctx := global.New(context.Background(), cfg, nil, "test", "", nil)
	app := fiber.New()
	AddDynamicJobsRoutes(app, ctx)
	put := func(body string) {
		t.Helper()
		req := httptest.NewRequest("PUT", "/jobs/job-1", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil || resp.StatusCode != fiber.StatusOK {
			t.Fatalf("status %v err %v", resp.StatusCode, err)
		}
	}
	job := `"name":"Quality Movies","enabled":true,"type":"popular","source":"tmdb","media":"movie","limit":20,"rule_set_id":"quality"`
	put(`{` + job + `}`)
	if !ctx.Config().GetDynamicJobByID("job-1").DryRun {
		t.Fatal("an update without dry_run switched the job to delivering")
	}
	put(`{` + job + `,"dry_run":false}`)
	if ctx.Config().GetDynamicJobByID("job-1").DryRun {
		t.Fatal("dry_run:false did not turn dry run off")
	}
}

func TestJobsFromTemplatesStartInDryRun(t *testing.T) {
	cfg := portableTestConfig(t)
	cfg.Jobs.SyncInterval = "1h"
	cfg.Radarr.URL = "http://radarr.invalid"
	ctx := global.New(context.Background(), cfg, nil, "test", "", nil)
	app := fiber.New()
	AddDynamicJobsRoutes(app, ctx)
	resp, err := app.Test(httptest.NewRequest("POST", "/jobs/recipes/balanced-trending-movies", nil), -1)
	if err != nil || resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("status %v err %v", resp.StatusCode, err)
	}
	jobs := ctx.Config().Jobs.List
	if created := jobs[len(jobs)-1]; !created.DryRun || created.Enabled {
		t.Fatalf("job from template: dry run %t, enabled %t; want dry run and disabled", created.DryRun, created.Enabled)
	}
}
