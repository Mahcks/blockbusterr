package jobs

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/integrations"
)

func TestNewDiscoveryClient(t *testing.T) {
	cfg := &config.Config{}
	cfg.Trakt.ClientID = "configured"
	cfg.TMDB.APIKey = "configured"
	cfg.Simkl.ClientID = "configured"
	for _, source := range []string{"trakt", "tmdb", "simkl"} {
		client, err := NewDiscoveryClient(cfg, source)
		if err != nil {
			t.Fatalf("source %s: %v", source, err)
		}
		if client.Source() != source {
			t.Fatalf("source = %s, want %s", client.Source(), source)
		}
	}
	if _, err := NewDiscoveryClient(cfg, "other"); err == nil {
		t.Fatal("expected invalid source error")
	}
}

func TestNewDiscoveryClientRejectsUnconfiguredProvider(t *testing.T) {
	if _, err := NewDiscoveryClient(&config.Config{}, "simkl"); err == nil {
		t.Fatal("expected missing Simkl credentials error")
	}
}

func TestDynamicExecutorReturnsProviderConfigurationError(t *testing.T) {
	executor := &DynamicJobExecutor{Config: &config.Config{}}
	err := executor.Execute(t.Context(), config.DynamicJob{Type: "trending", Source: "simkl", MediaType: "movie", Limit: 1})
	if err == nil {
		t.Fatal("expected provider configuration error")
	}
}

func TestConfigForJobUsesAssignedRuleSet(t *testing.T) {
	cfg := &config.Config{}
	cfg.Filters.Movies.MinRating = 7
	cfg.Filters.Movies.BlacklistedTMDBIds = []int{1}
	cfg.MigrateRuleSets()
	job := config.DynamicJob{MediaType: "movie"}
	effective, err := configForJob(cfg, job)
	if err != nil {
		t.Fatal(err)
	}
	if got := effective.Filters.Movies.MinRating; got != 7 {
		t.Fatalf("inherited minimum rating = %v, want 7", got)
	}
	if blocked := effective.Filters.Movies.BlacklistedTMDBIds; len(blocked) != 1 || blocked[0] != 1 {
		t.Fatalf("migrated blocked TMDB IDs = %v, want [1]", blocked)
	}
	cfg.TitleExceptions.BlockedMovieTMDBIDs = []int{2}
	effective, err = configForJob(cfg, job)
	if err != nil {
		t.Fatal(err)
	}
	blocked := effective.Filters.Movies.BlacklistedTMDBIds
	if len(blocked) != 1 || blocked[0] != 2 {
		t.Fatalf("effective blocked TMDB IDs = %v, want [2] after replacing title exceptions", blocked)
	}
	if cfg.Filters.Movies.MinRating != 7 {
		t.Fatal("custom filters mutated the global config")
	}
}

func TestSupportsSource(t *testing.T) {
	if !SupportsSource("trending", "tmdb") || !SupportsSource("watched", "simkl") || !SupportsSource("anticipated", "tmdb") {
		t.Fatal("expected supported source")
	}
	if SupportsSource("collected", "tmdb") {
		t.Fatal("TMDB must not support collected jobs")
	}
}

func TestTMDBAnticipatedMovies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/movie/upcoming":
			_, _ = io.WriteString(w, `{"page":1,"total_pages":1,"results":[{"id":10,"title":"Upcoming Film","release_date":"2026-08-01","original_language":"en"},{"id":404,"title":"Missing Details"}]}`)
		case "/movie/10":
			_, _ = io.WriteString(w, `{"runtime":115,"origin_country":["US"],"imdb_id":"tt0000010"}`)
		case "/movie/404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"status_code":34}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	prevBase := integrations.TMDBAPIBaseURL
	integrations.TMDBAPIBaseURL = server.URL
	t.Cleanup(func() { integrations.TMDBAPIBaseURL = prevBase })

	cfg := &config.Config{}
	cfg.TMDB.APIKey = "configured"
	client, err := NewDiscoveryClient(cfg, "tmdb")
	if err != nil {
		t.Fatal(err)
	}

	movies, err := client.GetAnticipatedMovies(t.Context(), 5)
	if err != nil {
		t.Fatalf("GetAnticipatedMovies() error = %v", err)
	}
	if len(movies) != 2 || movies[0].Movie.Title != "Upcoming Film" || movies[0].Movie.IDs.TMDB != 10 || movies[1].Movie.Title != "Missing Details" {
		t.Fatalf("movies = %+v", movies)
	}
	if _, err := client.GetAnticipatedShows(t.Context(), 5); err == nil {
		t.Fatal("TMDB does not support anticipated shows; expected an error")
	}
}
