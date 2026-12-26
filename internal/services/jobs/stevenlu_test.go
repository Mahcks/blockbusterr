package jobs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/integrations"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

func TestStevenLuNeedsNoCredentials(t *testing.T) {
	cfg := &config.Config{}
	if !slices.Contains(ConfiguredDiscoveryProviders(cfg), "stevenlu") {
		t.Fatal("Steven Lu should be available without any configuration")
	}
	client, err := NewDiscoveryClient(cfg, "stevenlu")
	if err != nil {
		t.Fatal(err)
	}
	if client.tmdb != nil {
		t.Fatal("no TMDB client should be created without an API key")
	}
	cfg.TMDB.APIKey = "configured"
	if client, _ := NewDiscoveryClient(cfg, "stevenlu"); client.tmdb == nil {
		t.Fatal("a TMDB key should enable hydration")
	}
}

func TestStevenLuPopularMovies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"title":"One","tmdb_id":1,"imdb_id":"tt0000001"},{"title":"Two","tmdb_id":2,"imdb_id":"tt0000002"}]`)
	}))
	defer server.Close()

	client := &DiscoveryClient{provider: enums.DiscoveryProviderStevenLu, stevenlu: integrations.NewStevenLu(integrations.StevenLuConfig{FeedURL: server.URL})}
	movies, err := client.GetPopularMovies(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 1 || movies[0].Title != "One" {
		t.Fatalf("movies = %+v, want the first feed entry", movies)
	}
	if _, err := client.GetPopularShows(context.Background(), 10); err == nil {
		t.Fatal("Steven Lu has no shows; expected an error")
	}
}

func TestStevenLuIsMovieOnlyPopularSource(t *testing.T) {
	if !SupportsSource("popular", "stevenlu") || SupportsSource("trending", "stevenlu") {
		t.Fatal("Steven Lu should be offered for Popular jobs only")
	}
	if !SupportsSourceMedia("popular", "stevenlu", "movie") || SupportsSourceMedia("popular", "stevenlu", "show") {
		t.Fatal("Steven Lu should support movies only")
	}
	if !SupportsSourceMedia("popular", "tmdb", "show") {
		t.Fatal("other sources keep their media types")
	}

	popular := GetAvailableJobTypes(ConfiguredDiscoveryProviders(&config.Config{}), nil)["popular"]
	if !slices.Contains(popular.Sources, "stevenlu") || !slices.Equal(popular.SourceMedia["stevenlu"], []string{"movie"}) {
		t.Fatalf("popular definition = %+v", popular)
	}
}
