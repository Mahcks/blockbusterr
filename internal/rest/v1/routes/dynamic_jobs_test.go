package routes

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/global"
	"github.com/mahcks/blockbusterr/internal/services/jobs"
)

type dynamicJobsTestContext struct {
	context.Context
	cfg        *config.Config
	executions *jobs.ExecutionCoordinator
}

func (c dynamicJobsTestContext) Config() *config.Config       { return c.cfg }
func (c dynamicJobsTestContext) Database() *database.Database { return nil }
func (c dynamicJobsTestContext) Metadata() global.Metadata    { return global.Metadata{Version: "test"} }
func (c dynamicJobsTestContext) ReloadConfig() error          { return nil }
func (c dynamicJobsTestContext) ExecutionCoordinator() *jobs.ExecutionCoordinator {
	return c.executions
}

func TestValidateDynamicJobSources(t *testing.T) {
	cfg := &config.Config{}
	cfg.Trakt.ClientID = "configured"
	cfg.TMDB.APIKey = "configured"
	cfg.Simkl.ClientID = "configured"
	cfg.MDBList.APIKey = "configured"
	cfg.Letterboxd.ExperimentalScraping = true
	tests := []struct {
		name    string
		job     config.DynamicJob
		wantErr bool
	}{
		{name: "TMDB trending", job: config.DynamicJob{Name: "Trending", Type: "trending", Source: "tmdb", MediaType: "movie", Limit: 50}},
		{name: "Simkl watched", job: config.DynamicJob{Name: "Watched", Type: "watched", Source: "simkl", MediaType: "show", Limit: 50, Period: "weekly"}},
		{name: "TMDB collected unsupported", job: config.DynamicJob{Name: "Collected", Type: "collected", Source: "tmdb", MediaType: "movie", Limit: 50, Period: "weekly"}, wantErr: true},
		{name: "Simkl yearly unsupported", job: config.DynamicJob{Name: "Watched", Type: "watched", Source: "simkl", MediaType: "movie", Limit: 50, Period: "yearly"}, wantErr: true},
		{name: "Simkl limit", job: config.DynamicJob{Name: "Trending", Type: "trending", Source: "simkl", MediaType: "movie", Limit: 501}, wantErr: true},
		{name: "Negative delivery limit", job: config.DynamicJob{Name: "Trending", Type: "trending", Source: "tmdb", MediaType: "movie", Limit: 50, DeliveryLimit: -1}, wantErr: true},
		{name: "TMDB recommendations", job: config.DynamicJob{Name: "Because you watched", Type: "recommendations", Source: "tmdb", MediaType: "movie", Limit: 50, RecommendationSeeds: []int{550, 680}}},
		{name: "Recommendations need seeds", job: config.DynamicJob{Name: "Empty", Type: "recommendations", Source: "tmdb", MediaType: "movie", Limit: 50}, wantErr: true},
		{name: "Recommendations reject invalid seeds", job: config.DynamicJob{Name: "Invalid", Type: "recommendations", Source: "tmdb", MediaType: "show", Limit: 50, RecommendationSeeds: []int{0}}, wantErr: true},
		{name: "Recommendations accept seed list", job: config.DynamicJob{Name: "From list", Type: "recommendations", Source: "tmdb", MediaType: "movie", Limit: 50, RecommendationList: &config.RecommendationSeedList{Source: "tmdb", List: config.ListLocator{Kind: "public_list", ListID: "123"}}}},
		{name: "Anime series type", job: config.DynamicJob{Name: "Anime", Type: "popular", Source: "tmdb", MediaType: "show", Limit: 50, SeriesType: "anime"}},
		{name: "Movie series type", job: config.DynamicJob{Name: "Wrong", Type: "popular", Source: "tmdb", MediaType: "movie", Limit: 50, SeriesType: "anime"}, wantErr: true},
		{name: "List URL rejected", job: config.DynamicJob{Name: "Unsafe", Type: "list", Source: "trakt", MediaType: "movie", Limit: 50, List: &config.ListLocator{Kind: "public_list", ListID: "https://example.com/list"}}, wantErr: true},
		{name: "MDBList public list", job: config.DynamicJob{Name: "MDBList", Type: "list", Source: "mdblist", MediaType: "movie", Limit: 50, List: &config.ListLocator{Kind: "public_list", ListID: "123"}}},
		{name: "Letterboxd public list", job: config.DynamicJob{Name: "Letterboxd", Type: "list", Source: "letterboxd", MediaType: "movie", Limit: 50, List: &config.ListLocator{Kind: "public_list", Owner: "max", ListID: "weekend"}}},
		{name: "Letterboxd owner required", job: config.DynamicJob{Name: "Letterboxd", Type: "list", Source: "letterboxd", MediaType: "movie", Limit: 50, List: &config.ListLocator{Kind: "public_list", ListID: "weekend"}}, wantErr: true},
		{name: "Steven Lu popular movies", job: config.DynamicJob{Name: "Steven Lu", Type: "popular", Source: "stevenlu", MediaType: "movie", Limit: 50}},
		{name: "Steven Lu has no shows", job: config.DynamicJob{Name: "Steven Lu", Type: "popular", Source: "stevenlu", MediaType: "show", Limit: 50}, wantErr: true},
		{name: "Steven Lu only for popular", job: config.DynamicJob{Name: "Steven Lu", Type: "trending", Source: "stevenlu", MediaType: "movie", Limit: 50}, wantErr: true},
		{name: "TMDB anticipated movies", job: config.DynamicJob{Name: "Upcoming", Type: "anticipated", Source: "tmdb", MediaType: "movie", Limit: 50}},
		{name: "TMDB anticipated shows unsupported", job: config.DynamicJob{Name: "Upcoming Shows", Type: "anticipated", Source: "tmdb", MediaType: "show", Limit: 50}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateDynamicJob(cfg, test.job)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateDynamicJob() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestValidateDynamicJobStevenLuWithoutCredentials(t *testing.T) {
	job := config.DynamicJob{Name: "Steven Lu", Type: "popular", Source: "stevenlu", MediaType: "movie", Limit: 50}
	if err := validateDynamicJob(&config.Config{}, job); err != nil {
		t.Fatalf("Steven Lu needs no configuration: %v", err)
	}
}

func TestValidateDynamicJobRejectsUnconfiguredProvider(t *testing.T) {
	job := config.DynamicJob{Name: "Trending", Type: "trending", Source: "simkl", MediaType: "movie", Limit: 50}
	if err := validateDynamicJob(&config.Config{}, job); err == nil {
		t.Fatal("expected unconfigured provider error")
	}
}

func TestValidateDynamicJobRankedCapacity(t *testing.T) {
	for _, media := range []string{"movie", "show"} {
		for _, capacity := range []int{-1, 0, 1, 3} {
			cfg := &config.Config{}
			cfg.TMDB.APIKey = "configured"
			cfg.Scoring.Enabled = true
			cfg.Jobs.Selection.Enabled = true
			cfg.Jobs.Selection.MovieLimit = capacity
			cfg.Jobs.Selection.ShowLimit = capacity
			job := config.DynamicJob{ID: "ranked", Name: "Ranked", Type: "popular", Source: "tmdb", MediaType: media, Limit: 20, SelectionCycle: true, MinimumPicks: 2}
			err := validateDynamicJob(cfg, job)
			wantErr := capacity < 0 || capacity == 1
			if (err != nil) != wantErr {
				t.Fatalf("media=%s capacity=%d err=%v", media, capacity, err)
			}
		}
	}
}

func TestValidateDynamicJobRejectsInvalidCustomFilters(t *testing.T) {
	cfg := &config.Config{}
	cfg.TMDB.APIKey = "configured"
	job := config.DynamicJob{Name: "Trending", Type: "trending", Source: "tmdb", MediaType: "movie", Limit: 50, UseCustomFilters: true}
	job.Filters.Movies.BlacklistedMinYear = 2025
	job.Filters.Movies.BlacklistedMaxYear = 2000
	if err := validateDynamicJob(cfg, job); err == nil {
		t.Fatal("expected invalid custom filter range error")
	}
}

func TestCreateRecipeSeedsDisabledJobAndDedicatedRules(t *testing.T) {
	cfg := &config.Config{ConfigFilePath: filepath.Join(t.TempDir(), "config.yaml")}
	cfg.TMDB.APIKey = "configured"
	cfg.Radarr.URL, cfg.Radarr.APIKey = "http://radarr", "key"
	cfg.MigrateRuleSets()
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})

	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/recipes/balanced-trending-movies", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d body=%s", response.StatusCode, body)
	}
	var job config.DynamicJob
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job.Enabled || job.Source != "tmdb" || job.SyncInterval != "24h" || job.DeliveryLimit != 5 || job.RuleSetID == config.DefaultMoviesRuleSetID {
		t.Fatalf("unexpected recipe job: %+v", job)
	}
	rules, ok := cfg.RuleSetByID(job.RuleSetID)
	if !ok || rules.Movies == nil || rules.Movies.MinRating != 6.5 || rules.Movies.MinVotes != 250 {
		t.Fatalf("unexpected recipe rules: %+v", rules)
	}
}

func TestCreateRecipeReusesDefaultRulesWhenRecipeHasNoOverrides(t *testing.T) {
	cfg := &config.Config{ConfigFilePath: filepath.Join(t.TempDir(), "config.yaml")}
	cfg.TMDB.APIKey, cfg.TMDB.SessionID, cfg.TMDB.AccountID = "configured", "session", 1
	cfg.Radarr.URL, cfg.Radarr.APIKey = "http://radarr", "key"
	cfg.MigrateRuleSets()
	ruleCount := len(cfg.RuleSets)
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})

	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/recipes/personal-watchlist", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d body=%s", response.StatusCode, body)
	}
	var job config.DynamicJob
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job.RuleSetID != config.DefaultMoviesRuleSetID || len(cfg.RuleSets) != ruleCount {
		t.Fatalf("recipe created redundant rules: job=%+v rules=%d want=%d", job, len(cfg.RuleSets), ruleCount)
	}
}

func TestSelectionPreviewRequiresOptIn(t *testing.T) {
	cfg := &config.Config{}
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})
	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/selection/preview", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusConflict {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusConflict)
	}
}

func TestRankedSelectionJobCannotTriggerIndependently(t *testing.T) {
	cfg := &config.Config{}
	cfg.Jobs.Selection.Enabled = true
	cfg.Jobs.List = []config.DynamicJob{{ID: "ranked", Name: "Ranked", Enabled: true, SelectionCycle: true, Source: "tmdb", Type: "trending", MediaType: "movie"}}
	cfg.TMDB.APIKey = "configured"
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})
	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/ranked/trigger", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusConflict {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusConflict)
	}
}

func TestUpdateJobCopiesRouteIDBeforeFiberReusesRequestBuffer(t *testing.T) {
	cfg := &config.Config{ConfigFilePath: filepath.Join(t.TempDir(), "config.yaml")}
	cfg.TMDB.APIKey = "configured"
	cfg.MigrateRuleSets()
	cfg.Jobs.List = []config.DynamicJob{{ID: "browser-one", Name: "Before", Source: "tmdb", Type: "trending", MediaType: "movie", RuleSetID: config.DefaultMoviesRuleSetID}}
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})

	body := `{"id":"browser-one","name":"After","source":"tmdb","type":"trending","media":"movie","limit":20,"rule_set_id":"default-movies"}`
	request := httptest.NewRequest("PUT", "/v1/jobs/browser-one", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request, -1)
	if err != nil || response.StatusCode != fiber.StatusOK {
		t.Fatalf("update status=%d err=%v", response.StatusCode, err)
	}
	for range 10 {
		_, _ = app.Test(httptest.NewRequest("GET", "/v1/jobs/dynamic/reused-path", nil), -1)
	}
	if got := cfg.Jobs.List[0].ID; got != "browser-one" {
		t.Fatalf("saved job ID changed after request buffer reuse: %q", got)
	}
}

func TestTriggerRejectsJobAlreadyRunning(t *testing.T) {
	cfg := &config.Config{}
	cfg.TMDB.APIKey = "configured"
	cfg.Jobs.List = []config.DynamicJob{{ID: "job", Name: "Job", Enabled: true, Source: "tmdb", Type: "trending", MediaType: "movie"}}
	coordinator := jobs.NewExecutionCoordinator(t.Context())
	release := make(chan struct{})
	if err := coordinator.Start(t.Context(), "job", func(context.Context) error { <-release; return nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(release); coordinator.Stop() })
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: t.Context(), cfg: cfg, executions: coordinator})
	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/job/trigger", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusConflict {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d body=%s", response.StatusCode, body)
	}
}

func TestCustomizeRulesCreatesAndAssignsJobSpecificCopy(t *testing.T) {
	cfg := &config.Config{ConfigFilePath: filepath.Join(t.TempDir(), "config.yaml")}
	cfg.Filters.Movies.MinRating = 7
	cfg.MigrateRuleSets()
	cfg.Jobs.List = []config.DynamicJob{{ID: "job-1", Name: "Trending Simkl", MediaType: "movie", RuleSetID: config.DefaultMoviesRuleSetID}}
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})

	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/job-1/customize-rules", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusCreated {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusCreated)
	}
	var result struct {
		RuleSet config.RuleSet    `json:"rule_set"`
		Job     config.DynamicJob `json:"job"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.RuleSet.ID == config.DefaultMoviesRuleSetID || result.Job.RuleSetID != result.RuleSet.ID {
		t.Fatalf("job assignment = %q, cloned rule set = %q", result.Job.RuleSetID, result.RuleSet.ID)
	}
	if result.RuleSet.Name != "Trending Simkl Rules" || result.RuleSet.Movies == nil || result.RuleSet.Movies.MinRating != 7 {
		t.Fatalf("unexpected cloned rule set: %+v", result.RuleSet)
	}
}

func TestMigrateLegacyJobsPersistsUpgrade(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := &config.Config{ConfigFilePath: configPath}
	cfg.Jobs.TrendingMovies.Enabled = true
	cfg.Jobs.TrendingMovies.Limit = 75
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})

	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/migrate", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusOK)
	}
	if info, err := os.Stat(configPath); err != nil || info.Size() == 0 {
		t.Fatalf("saved config missing or empty: %v", err)
	}
	if cfg.Jobs.TrendingMovies.Enabled || len(cfg.Jobs.List) != 1 || cfg.Jobs.List[0].Limit != 75 {
		t.Fatalf("unexpected migrated config: %+v", cfg.Jobs)
	}
}

func TestMigrateLegacyJobsRestoresStateWhenSaveFails(t *testing.T) {
	cfg := &config.Config{ConfigFilePath: filepath.Join(t.TempDir(), "missing", "config.yaml")}
	cfg.Jobs.TrendingMovies.Enabled = true
	app := fiber.New()
	AddDynamicJobsRoutes(app.Group("/v1"), dynamicJobsTestContext{Context: context.Background(), cfg: cfg})

	response, err := app.Test(httptest.NewRequest("POST", "/v1/jobs/migrate", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusInternalServerError)
	}
	if !cfg.Jobs.TrendingMovies.Enabled || len(cfg.Jobs.List) != 0 {
		t.Fatalf("failed migration changed config: %+v", cfg.Jobs)
	}
}
