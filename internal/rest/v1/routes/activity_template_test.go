package routes

import (
	"html/template"
	"strings"
	"testing"

	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

func TestActivityTableSupportsLanguage(t *testing.T) {
	tmpl, err := template.New("activity_table").Funcs(template.FuncMap{
		"sourceLabel": enums.SourceLabel,
		"mul":         func(a, b float64) float64 { return a * b },
		"add":         func(a, b int) int { return a + b },
		"sub":         func(a, b int) int { return a - b },
		"contains":    strings.Contains,
	}).ParseFiles("../../../../web/templates/activity_table.html")
	if err != nil {
		t.Fatal(err)
	}

	data := map[string]any{
		"Page":       1,
		"TotalPages": 1,
		"Logs": []activityLogGroup{{
			Log: database.ActivityLog{Title: "Test", Language: "en", JobType: "Balanced Trending", Source: "tmdb"},
		}},
	}
	var out strings.Builder
	if err := tmpl.ExecuteTemplate(&out, "activity_table.html", data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Balanced Trending · TMDB") {
		t.Fatal(`the source is not shown as "TMDB"`)
	}
}

func TestActivityTableMarksDryRunEntries(t *testing.T) {
	tmpl, err := template.New("activity_table").Funcs(template.FuncMap{
		"sourceLabel": enums.SourceLabel,
		"mul":         func(a, b float64) float64 { return a * b },
		"add":         func(a, b int) int { return a + b },
		"sub":         func(a, b int) int { return a - b },
		"contains":    strings.Contains,
	}).ParseFiles("../../../../web/templates/activity_table.html")
	if err != nil {
		t.Fatal(err)
	}
	logs := []activityLogGroup{
		{Log: database.ActivityLog{ID: 1, JobID: "trial", Title: "Simulated", Status: "requested", Message: "[DRY RUN] Would be requested via Jellyseerr"}},
		{Log: database.ActivityLog{ID: 2, JobID: "live", Title: "Delivered", Status: "requested", Message: "Requested via Jellyseerr"}},
		{Log: database.ActivityLog{ID: 3, JobID: "trial", Title: "Rejected in trial", Status: "rejected", Message: "Rating too low"}},
		{Log: database.ActivityLog{ID: 4, JobID: "live", Title: "Rejected live", Status: "rejected", Message: "Rating too low"}},
	}
	for name, data := range map[string]map[string]any{
		"per job":      {"Page": 1, "TotalPages": 1, "Logs": logs, "DryRunJobs": map[string]bool{"trial": true}},
		"without jobs": {"Page": 1, "TotalPages": 1, "Logs": logs},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			if err := tmpl.ExecuteTemplate(&out, "activity_table.html", data); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			if strings.Count(html, "activity-status-simulated") != 1 || !strings.Contains(html, "would request") {
				t.Fatal("the dry-run entry is not marked as would request")
			}
			warned := strings.Count(html, "Dry run is on, but Add anyway really sends")
			if want := map[string]int{"per job": 1, "without jobs": 0}[name]; warned != want {
				t.Fatalf("%d Add anyway warnings, want %d", warned, want)
			}
		})
	}
}
