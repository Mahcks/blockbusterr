package integrations

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const stevenLuSample = `[
 {"title":"Avengers: Doomsday","tmdb_id":1003596,"imdb_id":"tt21357150","poster_url":"http://image.tmdb.org/t/p/w500/a.jpg","genres":["science_fiction","action"]},
 {"title":"No IDs","tmdb_id":0,"imdb_id":""},
 {"title":"IMDb only","imdb_id":"tt0111161","genres":["drama"]},
 {"title":"Bad IMDb","tmdb_id":550,"imdb_id":"550"}
]`

func TestStevenLuGetMovies(t *testing.T) {
	// The real feed is served gzip-compressed; serve it the same way.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = io.WriteString(zw, stevenLuSample)
		_ = zw.Close()
	}))
	defer server.Close()

	movies, err := NewStevenLu(StevenLuConfig{FeedURL: server.URL}).GetMovies(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 3 {
		t.Fatalf("got %d movies, want 3 (entry without IDs skipped): %+v", len(movies), movies)
	}
	first := movies[0]
	if first.Title != "Avengers: Doomsday" || first.IDs.TMDB != 1003596 || first.IDs.IMDB != "tt21357150" {
		t.Fatalf("first movie = %+v", first)
	}
	if strings.Join(first.Genres, ",") != "science-fiction,action" {
		t.Fatalf("genres = %v, want rule genre names", first.Genres)
	}
	if movies[1].IDs.IMDB != "tt0111161" || movies[1].IDs.TMDB != 0 {
		t.Fatalf("IMDb-only movie = %+v", movies[1])
	}
	if movies[2].IDs.TMDB != 550 || movies[2].IDs.IMDB != "" {
		t.Fatalf("invalid IMDb ID should be dropped: %+v", movies[2])
	}

	limited, err := NewStevenLu(StevenLuConfig{FeedURL: server.URL}).GetMovies(context.Background(), 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit 1: %d movies, err %v", len(limited), err)
	}
}

func TestStevenLuFeedErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			_, _ = io.WriteString(w, "<html>not json</html>")
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	_, err := NewStevenLu(StevenLuConfig{FeedURL: server.URL}).GetMovies(context.Background(), 0)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
		t.Fatalf("error = %v, want APIError 403", err)
	}
	if _, err := NewStevenLu(StevenLuConfig{FeedURL: server.URL + "/broken"}).GetMovies(context.Background(), 0); err == nil {
		t.Fatal("expected an error for a feed that is not JSON")
	}
}

func TestTMDBHydrateMoviesFillsOnlyMissingDetails(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "test"})
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body := `{"title":"TMDB Title","release_date":"2026-12-18","original_language":"en","overview":"From TMDB","vote_average":7.4,"vote_count":1200,"runtime":150,"imdb_id":"","genres":[{"id":878},{"id":28}],"release_dates":{"results":[]}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewBufferString(body)), Request: request}, nil
	})

	movies := []Movie{{Title: "Feed Title", IDs: IDs{TMDB: 1003596, IMDB: "tt21357150"}, Genres: []string{"action"}}}
	if err := client.HydrateMovies(context.Background(), movies); err != nil {
		t.Fatal(err)
	}
	got := movies[0]
	if got.Title != "Feed Title" || strings.Join(got.Genres, ",") != "action" {
		t.Fatalf("details from the source were replaced: %+v", got)
	}
	if got.Year != 2026 || got.Rating != 7.4 || got.Votes != 1200 || got.Language != "en" || got.Runtime != 150 || got.Overview != "From TMDB" {
		t.Fatalf("missing details not filled: %+v", got)
	}
	if got.IDs.IMDB != "tt21357150" {
		t.Fatalf("an empty TMDB IMDb ID erased the feed's: %q", got.IDs.IMDB)
	}
}
