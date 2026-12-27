package jobs

import (
	"testing"

	"github.com/mahcks/blockbusterr/config"
)

func TestDryRunEnabled(t *testing.T) {
	t.Setenv("BLOCKBUSTERR_DRY_RUN", "")
	if !DryRunEnabled("dev") {
		t.Fatal("development builds must be dry-run")
	}
	if DryRunEnabled("v2.0.0-beta.4") {
		t.Fatal("release builds must deliver by default")
	}

	t.Setenv("BLOCKBUSTERR_DRY_RUN", "true")
	if !DryRunEnabled("v2.0.0-beta.4") {
		t.Fatal("BLOCKBUSTERR_DRY_RUN=true must enable dry-run")
	}

	t.Setenv("BLOCKBUSTERR_DRY_RUN", "invalid")
	if DryRunEnabled("v2.0.0-beta.4") {
		t.Fatal("invalid values must not enable dry-run")
	}
}

func TestJobDryRunCanOnlyBeAddedNeverLifted(t *testing.T) {
	t.Setenv("BLOCKBUSTERR_DRY_RUN", "")
	cfg := &config.Config{}
	live, trial := config.DynamicJob{ID: "live"}, config.DynamicJob{ID: "trial", DryRun: true}
	cases := []struct {
		name     string
		forced   bool
		settings bool
		job      config.DynamicJob
		wantDry  bool
		wantAll  bool
	}{
		{"live job", false, false, live, false, false},
		{"job in dry run", false, false, trial, true, false},
		{"Settings dry run", false, true, live, true, true},
		{"forced dry run", true, false, live, true, true},
	}
	for _, tc := range cases {
		cfg.Jobs.DryRun = tc.settings
		if got := JobDryRun(tc.forced, cfg, tc.job); got != tc.wantDry {
			t.Errorf("%s: JobDryRun = %t, want %t", tc.name, got, tc.wantDry)
		}
		version := "v2.1.0"
		if tc.forced {
			version = "dev"
		}
		if got := AllJobsDryRun(version, cfg); got != tc.wantAll {
			t.Errorf("%s: AllJobsDryRun = %t, want %t", tc.name, got, tc.wantAll)
		}
	}
}
