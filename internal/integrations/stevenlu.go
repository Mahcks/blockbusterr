package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// StevenLuFeedURL is the public Steven Lu popular movies feed, the list behind
// Radarr's StevenLu import list. It needs no account or API key. It moved here
// from s3.amazonaws.com/popular-movies, which is no longer supported.
const StevenLuFeedURL = "https://popular-movies-data.stevenlu.com/movies.json"

// stevenLuBodyLimit caps the feed size; the list normally holds a few dozen movies.
const stevenLuBodyLimit = 4 << 20

type StevenLu struct {
	feedURL    string
	httpClient *http.Client
}

type StevenLuConfig struct {
	// FeedURL overrides StevenLuFeedURL; tests use it.
	FeedURL string
}

func NewStevenLu(config StevenLuConfig) *StevenLu {
	feedURL := config.FeedURL
	if feedURL == "" {
		feedURL = StevenLuFeedURL
	}
	return &StevenLu{feedURL: feedURL, httpClient: &http.Client{Timeout: 20 * time.Second}}
}

type stevenLuItem struct {
	Title  string   `json:"title"`
	TMDBID int      `json:"tmdb_id"`
	IMDBID string   `json:"imdb_id"`
	Genres []string `json:"genres"`
}

// GetMovies returns the feed in its published order. Entries without a TMDB
// or IMDb ID are skipped because they cannot be matched safely.
func (s *StevenLu) GetMovies(ctx context.Context, limit int) ([]Movie, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	response, err := doRequest(s.httpClient, req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, newAPIError("Steven Lu", response)
	}

	var items []stevenLuItem
	if err := json.NewDecoder(io.LimitReader(response.Body, stevenLuBodyLimit)).Decode(&items); err != nil {
		return nil, fmt.Errorf("steven lu feed could not be read: %w", err)
	}

	movies := make([]Movie, 0, len(items))
	for _, item := range items {
		imdbID := strings.TrimSpace(item.IMDBID)
		if item.TMDBID <= 0 && !strings.HasPrefix(imdbID, "tt") {
			continue
		}
		if !strings.HasPrefix(imdbID, "tt") {
			imdbID = ""
		}
		movies = append(movies, Movie{
			Title:  strings.TrimSpace(item.Title),
			IDs:    IDs{TMDB: max(item.TMDBID, 0), IMDB: imdbID},
			Genres: stevenLuGenres(item.Genres),
		})
		if limit > 0 && len(movies) >= limit {
			break
		}
	}
	return movies, nil
}

// stevenLuGenres converts feed genres such as "science_fiction" to the
// hyphenated names Blockbusterr's rules use, such as "science-fiction".
func stevenLuGenres(genres []string) []string {
	result := make([]string, 0, len(genres))
	for _, genre := range genres {
		genre = strings.ToLower(strings.TrimSpace(genre))
		if genre != "" {
			result = append(result, strings.NewReplacer("_", "-", " ", "-").Replace(genre))
		}
	}
	return result
}
