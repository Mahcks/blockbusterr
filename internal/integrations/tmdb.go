package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const TMDBImageBaseURL = "https://image.tmdb.org/t/p/w500"

// TMDBAPIOverrideEnv points TMDB requests at another server with the same
// API, such as the fake TMDB the end-to-end tests run (tests/e2e). Unset, the
// real TMDB is used.
const TMDBAPIOverrideEnv = "BLOCKBUSTERR_TMDB_API_URL"

var (
	TMDBAPIBaseURL   = tmdbAPIBase("3")
	TMDBAPIv4BaseURL = tmdbAPIBase("4")
)

func tmdbAPIBase(version string) string {
	if override := strings.TrimRight(strings.TrimSpace(os.Getenv(TMDBAPIOverrideEnv)), "/"); override != "" {
		return override + "/" + version
	}
	return "https://api.themoviedb.org/" + version
}

// TMDB is the client for interacting with TMDB API
type TMDB struct {
	apiKey     string
	sessionID  string
	accountID  int
	httpClient *http.Client
}

// TMDBConfig holds configuration for TMDB client
type TMDBConfig struct {
	APIKey    string
	SessionID string
	AccountID int
}

// NewTMDB creates a new TMDB API client
func NewTMDB(config TMDBConfig) *TMDB {
	return &TMDB{
		apiKey:    config.APIKey,
		sessionID: config.SessionID,
		accountID: config.AccountID,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// TMDBMovie represents a movie from TMDB
type TMDBMovie struct {
	ID           int    `json:"id"`
	Title        string `json:"title"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

// TMDBShow represents a TV show from TMDB
type TMDBShow struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

type tmdbListResponse[T any] struct {
	Page       int `json:"page"`
	TotalPages int `json:"total_pages"`
	Results    []T `json:"results"`
}

type tmdbMovieResult struct {
	ID               int     `json:"id"`
	Title            string  `json:"title"`
	ReleaseDate      string  `json:"release_date"`
	GenreIDs         []int   `json:"genre_ids"`
	OriginalLanguage string  `json:"original_language"`
	Overview         string  `json:"overview"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
}

type tmdbShowResult struct {
	ID               int      `json:"id"`
	Name             string   `json:"name"`
	FirstAirDate     string   `json:"first_air_date"`
	GenreIDs         []int    `json:"genre_ids"`
	OriginCountry    []string `json:"origin_country"`
	OriginalLanguage string   `json:"original_language"`
	Overview         string   `json:"overview"`
	VoteAverage      float64  `json:"vote_average"`
	VoteCount        int      `json:"vote_count"`
}

type tmdbShowDetails struct {
	EpisodeRunTime []int `json:"episode_run_time"`
	Networks       []struct {
		Name string `json:"name"`
	} `json:"networks"`
	ExternalIDs struct {
		IMDB string `json:"imdb_id"`
		TVDB int    `json:"tvdb_id"`
	} `json:"external_ids"`
	ContentRatings struct {
		Results []struct {
			Rating  string `json:"rating"`
			Country string `json:"iso_3166_1"`
		} `json:"results"`
	} `json:"content_ratings"`
}

type tmdbMovieCertifications struct {
	Runtime          int      `json:"runtime"`
	OriginCountry    []string `json:"origin_country"`
	IMDBID           string   `json:"imdb_id"`
	Title            string   `json:"title"`
	ReleaseDate      string   `json:"release_date"`
	OriginalLanguage string   `json:"original_language"`
	Overview         string   `json:"overview"`
	VoteAverage      float64  `json:"vote_average"`
	VoteCount        int      `json:"vote_count"`
	Genres           []struct {
		ID int `json:"id"`
	} `json:"genres"`
	ReleaseDates struct {
		Results []struct {
			Country string `json:"iso_3166_1"`
			Dates   []struct {
				Certification string `json:"certification"`
			} `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates"`
}

var tmdbMovieGenres = map[int]string{12: "adventure", 14: "fantasy", 16: "animation", 18: "drama", 27: "horror", 28: "action", 35: "comedy", 36: "history", 37: "western", 53: "thriller", 80: "crime", 99: "documentary", 878: "science-fiction", 9648: "mystery", 10402: "music", 10749: "romance", 10751: "family", 10752: "war", 10770: "tv-movie"}
var tmdbShowGenres = map[int]string{16: "animation", 18: "drama", 35: "comedy", 37: "western", 80: "crime", 99: "documentary", 9648: "mystery", 10751: "family", 10759: "action-adventure", 10762: "kids", 10763: "news", 10764: "reality", 10765: "sci-fi-fantasy", 10766: "soap", 10767: "talk", 10768: "war-politics"}

func (t *TMDB) get(ctx context.Context, endpoint string, query url.Values, target any) error {
	if t.apiKey == "" {
		return fmt.Errorf("TMDB API key is not configured")
	}
	query.Set("api_key", t.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, TMDBAPIBaseURL+endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("failed to create TMDB request: %w", err)
	}
	resp, err := doRequest(t.httpClient, req)
	if err != nil {
		return fmt.Errorf("TMDB request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TMDB API returned status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("failed to parse TMDB response: %w", err)
	}
	return nil
}

func yearFromDate(value string) int {
	if len(value) < 4 {
		return 0
	}
	year, _ := strconv.Atoi(value[:4])
	return year
}

func genreNames(ids []int, names map[int]string) []string {
	genres := make([]string, 0, len(ids))
	for _, id := range ids {
		if name := names[id]; name != "" {
			genres = append(genres, name)
		}
	}
	return genres
}

func (t *TMDB) getMovies(ctx context.Context, endpoint string, limit int) ([]Movie, error) {
	result := make([]Movie, 0, limit)
	for page := 1; len(result) < limit; page++ {
		var response tmdbListResponse[tmdbMovieResult]
		if err := t.get(ctx, endpoint, url.Values{"page": {strconv.Itoa(page)}, "language": {"en-US"}}, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Results {
			result = append(result, Movie{Title: item.Title, Year: yearFromDate(item.ReleaseDate), IDs: IDs{TMDB: item.ID}, Genres: genreNames(item.GenreIDs, tmdbMovieGenres), Language: item.OriginalLanguage, Overview: item.Overview, Rating: item.VoteAverage, Votes: item.VoteCount})
			if len(result) == limit {
				break
			}
		}
		if page >= response.TotalPages || len(response.Results) == 0 {
			break
		}
	}
	return result, t.enrichMovies(ctx, result, true)
}

func (t *TMDB) getShows(ctx context.Context, endpoint string, limit int) ([]Show, error) {
	result := make([]Show, 0, limit)
	for page := 1; len(result) < limit; page++ {
		var response tmdbListResponse[tmdbShowResult]
		if err := t.get(ctx, endpoint, url.Values{"page": {strconv.Itoa(page)}, "language": {"en-US"}}, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Results {
			show := Show{Title: item.Name, Year: yearFromDate(item.FirstAirDate), IDs: IDs{TMDB: item.ID}, Genres: genreNames(item.GenreIDs, tmdbShowGenres), Language: item.OriginalLanguage, Country: joinCountry(item.OriginCountry), Overview: item.Overview, Rating: item.VoteAverage, Votes: item.VoteCount}
			result = append(result, show)
			if len(result) == limit {
				break
			}
		}
		if page >= response.TotalPages || len(response.Results) == 0 {
			break
		}
	}
	return result, t.enrichShows(ctx, result)
}

func (t *TMDB) GetMovieRecommendations(ctx context.Context, seeds []int, limit int) ([]Movie, error) {
	result := make([]Movie, 0, limit)
	seen := make(map[int]bool, len(seeds)+limit)
	uniqueSeeds := make([]int, 0, len(seeds))
	for _, seed := range seeds {
		if seen[seed] {
			continue
		}
		seen[seed] = true
		uniqueSeeds = append(uniqueSeeds, seed)
	}
	for _, seed := range uniqueSeeds {
		for page := 1; len(result) < limit; page++ {
			var response tmdbListResponse[tmdbMovieResult]
			if err := t.get(ctx, fmt.Sprintf("/movie/%d/recommendations", seed), url.Values{"page": {strconv.Itoa(page)}, "language": {"en-US"}}, &response); err != nil {
				return nil, err
			}
			for _, item := range response.Results {
				if seen[item.ID] {
					continue
				}
				seen[item.ID] = true
				result = append(result, Movie{Title: item.Title, Year: yearFromDate(item.ReleaseDate), IDs: IDs{TMDB: item.ID}, Genres: genreNames(item.GenreIDs, tmdbMovieGenres), Language: item.OriginalLanguage, Overview: item.Overview, Rating: item.VoteAverage, Votes: item.VoteCount})
				if len(result) == limit {
					return result, t.enrichMovies(ctx, result, true)
				}
			}
			if page >= response.TotalPages || len(response.Results) == 0 {
				break
			}
		}
	}
	return result, t.enrichMovies(ctx, result, true)
}

func (t *TMDB) GetShowRecommendations(ctx context.Context, seeds []int, limit int) ([]Show, error) {
	result := make([]Show, 0, limit)
	seen := make(map[int]bool, len(seeds)+limit)
	uniqueSeeds := make([]int, 0, len(seeds))
	for _, seed := range seeds {
		if seen[seed] {
			continue
		}
		seen[seed] = true
		uniqueSeeds = append(uniqueSeeds, seed)
	}
	for _, seed := range uniqueSeeds {
		for page := 1; len(result) < limit; page++ {
			var response tmdbListResponse[tmdbShowResult]
			if err := t.get(ctx, fmt.Sprintf("/tv/%d/recommendations", seed), url.Values{"page": {strconv.Itoa(page)}, "language": {"en-US"}}, &response); err != nil {
				return nil, err
			}
			for _, item := range response.Results {
				if seen[item.ID] {
					continue
				}
				seen[item.ID] = true
				result = append(result, Show{Title: item.Name, Year: yearFromDate(item.FirstAirDate), IDs: IDs{TMDB: item.ID}, Genres: genreNames(item.GenreIDs, tmdbShowGenres), Language: item.OriginalLanguage, Country: joinCountry(item.OriginCountry), Overview: item.Overview, Rating: item.VoteAverage, Votes: item.VoteCount})
				if len(result) == limit {
					return result, t.enrichShows(ctx, result)
				}
			}
			if page >= response.TotalPages || len(response.Results) == 0 {
				break
			}
		}
	}
	return result, t.enrichShows(ctx, result)
}

func (t *TMDB) enrichShows(ctx context.Context, shows []Show) error {
	semaphore := make(chan struct{}, 8)
	var waitGroup sync.WaitGroup
	var errorMu sync.Mutex
	var enrichmentErrors []error
	attempted := 0
	for index := range shows {
		if shows[index].IDs.TMDB <= 0 {
			continue
		}
		attempted++
		waitGroup.Go(func() {
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			var details tmdbShowDetails
			if err := t.get(ctx, fmt.Sprintf("/tv/%d", shows[index].IDs.TMDB), url.Values{"append_to_response": {"external_ids,content_ratings"}, "language": {"en-US"}}, &details); err != nil {
				errorMu.Lock()
				enrichmentErrors = append(enrichmentErrors, fmt.Errorf("show %d enrichment failed: %w", shows[index].IDs.TMDB, err))
				errorMu.Unlock()
				return
			}
			shows[index].IDs.IMDB = details.ExternalIDs.IMDB
			shows[index].IDs.TVDB = details.ExternalIDs.TVDB
			if len(details.EpisodeRunTime) > 0 {
				shows[index].Runtime = details.EpisodeRunTime[0]
			}
			if len(details.Networks) > 0 {
				shows[index].Network = details.Networks[0].Name
			}
			shows[index].Certifications = showCertifications(details)
		})
	}
	waitGroup.Wait()
	return lookupResult(ctx, enrichmentErrors, attempted, 0)
}

func (t *TMDB) EnrichMovieCertifications(ctx context.Context, movies []Movie) error {
	return t.enrichMovies(ctx, movies, false)
}

// HydrateMovies fills details a source left out, such as year, rating, votes,
// and language, from each movie's TMDB record. Details already set are kept.
func (t *TMDB) HydrateMovies(ctx context.Context, movies []Movie) error {
	return t.enrichMovies(ctx, movies, true)
}

func (t *TMDB) enrichMovies(ctx context.Context, movies []Movie, includeMetadata bool) error {
	var waitGroup sync.WaitGroup
	semaphore := make(chan struct{}, 8)
	var errorMu sync.Mutex
	var enrichmentErrors []error
	attempted, known := 0, 0
	for index := range movies {
		if movies[index].IDs.TMDB <= 0 {
			continue
		}
		if !includeMetadata && len(movies[index].Certifications) > 0 {
			known++
			continue
		}
		attempted++
		waitGroup.Go(func() {
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			var details tmdbMovieCertifications
			if err := t.get(ctx, fmt.Sprintf("/movie/%d", movies[index].IDs.TMDB), url.Values{"append_to_response": {"release_dates"}}, &details); err != nil {
				errorMu.Lock()
				enrichmentErrors = append(enrichmentErrors, fmt.Errorf("movie %d certification enrichment failed: %w", movies[index].IDs.TMDB, err))
				errorMu.Unlock()
				return
			}
			movies[index].Certifications = movieCertifications(details)
			if includeMetadata {
				movies[index].Runtime = details.Runtime
				movies[index].Country = joinCountry(details.OriginCountry)
				if details.IMDBID != "" {
					movies[index].IDs.IMDB = details.IMDBID
				}
				fillMissingMovieDetails(&movies[index], details)
			}
		})
	}
	waitGroup.Wait()
	return lookupResult(ctx, enrichmentErrors, attempted, known)
}

func (t *TMDB) EnrichShowCertifications(ctx context.Context, shows []Show) error {
	var waitGroup sync.WaitGroup
	semaphore := make(chan struct{}, 8)
	var errorMu sync.Mutex
	var enrichmentErrors []error
	attempted, known := 0, 0
	for index := range shows {
		if shows[index].IDs.TMDB <= 0 {
			continue
		}
		if len(shows[index].Certifications) > 0 {
			known++
			continue
		}
		attempted++
		waitGroup.Go(func() {
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			var details tmdbShowDetails
			if err := t.get(ctx, fmt.Sprintf("/tv/%d", shows[index].IDs.TMDB), url.Values{"append_to_response": {"content_ratings"}}, &details); err != nil {
				errorMu.Lock()
				enrichmentErrors = append(enrichmentErrors, fmt.Errorf("show %d certification enrichment failed: %w", shows[index].IDs.TMDB, err))
				errorMu.Unlock()
				return
			}
			shows[index].Certifications = showCertifications(details)
		})
	}
	waitGroup.Wait()
	return lookupResult(ctx, enrichmentErrors, attempted, known)
}

func movieCertifications(details tmdbMovieCertifications) []Certification {
	result := []Certification{}
	for _, country := range details.ReleaseDates.Results {
		for _, release := range country.Dates {
			value := strings.ToUpper(strings.TrimSpace(release.Certification))
			if value != "" && !hasCertification(result, country.Country, value) {
				result = append(result, Certification{Value: value, Country: strings.ToUpper(country.Country), Source: "tmdb"})
			}
		}
	}
	return result
}

func showCertifications(details tmdbShowDetails) []Certification {
	result := []Certification{}
	for _, rating := range details.ContentRatings.Results {
		value := strings.ToUpper(strings.TrimSpace(rating.Rating))
		if value != "" && !hasCertification(result, rating.Country, value) {
			result = append(result, Certification{Value: value, Country: strings.ToUpper(rating.Country), Source: "tmdb"})
		}
	}
	return result
}

func hasCertification(certifications []Certification, country, value string) bool {
	for _, certification := range certifications {
		if strings.EqualFold(certification.Country, country) && strings.EqualFold(certification.Value, value) {
			return true
		}
	}
	return false
}

func (t *TMDB) GetTrendingMovies(ctx context.Context, limit int) ([]Movie, error) {
	return t.getMovies(ctx, "/trending/movie/day", limit)
}

func (t *TMDB) GetPopularMovies(ctx context.Context, limit int) ([]Movie, error) {
	return t.getMovies(ctx, "/movie/popular", limit)
}

func (t *TMDB) GetUpcomingMovies(ctx context.Context, limit int) ([]Movie, error) {
	return t.getMovies(ctx, "/movie/upcoming", limit)
}

func (t *TMDB) GetTrendingShows(ctx context.Context, limit int) ([]Show, error) {
	return t.getShows(ctx, "/trending/tv/day", limit)
}

func (t *TMDB) GetPopularShows(ctx context.Context, limit int) ([]Show, error) {
	return t.getShows(ctx, "/tv/popular", limit)
}

// GetMoviePosterURL fetches the poster URL for a movie by TMDB ID
func (t *TMDB) GetMoviePosterURL(ctx context.Context, tmdbID int) (string, error) {
	if t.apiKey == "" {
		return "", nil // Return empty if no API key configured
	}

	url := fmt.Sprintf("%s/movie/%d?api_key=%s", TMDBAPIBaseURL, tmdbID, t.apiKey)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := doRequest(t.httpClient, req)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("TMDB API returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response: %w", err)
	}

	var movie TMDBMovie
	if err := json.Unmarshal(body, &movie); err != nil {
		return "", fmt.Errorf("failed to parse response: %w", err)
	}

	if movie.PosterPath != "" {
		return TMDBImageBaseURL + movie.PosterPath, nil
	}

	return "", nil
}

// GetShowPosterURL fetches the poster URL for a TV show by TMDB ID
func (t *TMDB) GetShowPosterURL(ctx context.Context, tmdbID int) (string, error) {
	if t.apiKey == "" {
		return "", nil // Return empty if no API key configured
	}

	url := fmt.Sprintf("%s/tv/%d?api_key=%s", TMDBAPIBaseURL, tmdbID, t.apiKey)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := doRequest(t.httpClient, req)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("TMDB API returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response: %w", err)
	}

	var show TMDBShow
	if err := json.Unmarshal(body, &show); err != nil {
		return "", fmt.Errorf("failed to parse response: %w", err)
	}

	if show.PosterPath != "" {
		return TMDBImageBaseURL + show.PosterPath, nil
	}

	return "", nil
}

// PartialLookupError reports TMDB detail lookups that failed for some titles
// but not all, such as a title TMDB has since removed. Those titles keep only
// what their list provided: no runtime, IMDb ID or certifications. Callers
// treat it as a warning; any other error means the lookups as a whole failed.
type PartialLookupError struct {
	Failed, Titles int
	Err            error // The failed lookups, joined.
}

func (e *PartialLookupError) Error() string {
	return fmt.Sprintf("TMDB details could not be looked up for %d of %d titles: %v", e.Failed, e.Titles, e.Err)
}

func (e *PartialLookupError) Unwrap() error { return e.Err }

// IsPartialLookup reports whether err holds only PartialLookupErrors, possibly
// joined, so every title still has at least its list details.
func IsPartialLookup(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := err.(*PartialLookupError); ok {
		return true
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return false
	}
	for _, inner := range joined.Unwrap() {
		if !IsPartialLookup(inner) {
			return false
		}
	}
	return len(joined.Unwrap()) > 0
}

// lookupResult turns failed detail lookups into an error: none, a
// PartialLookupError when other titles have their details, or the joined
// failures when no title does, which points at the key or TMDB itself rather
// than single titles. known counts titles that needed no lookup because they
// already had the details, such as certifications found while listing.
func lookupResult(ctx context.Context, failures []error, attempted, known int) error {
	if len(failures) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	joined := errors.Join(failures...)
	if titles := attempted + known; len(failures) < titles {
		return &PartialLookupError{Failed: len(failures), Titles: titles, Err: joined}
	}
	return joined
}

// fillMissingMovieDetails copies TMDB details into fields the source left empty.
func fillMissingMovieDetails(movie *Movie, details tmdbMovieCertifications) {
	if movie.Title == "" {
		movie.Title = details.Title
	}
	if movie.Year == 0 {
		movie.Year = yearFromDate(details.ReleaseDate)
	}
	if movie.Language == "" {
		movie.Language = details.OriginalLanguage
	}
	if movie.Overview == "" {
		movie.Overview = details.Overview
	}
	if movie.Rating == 0 && movie.Votes == 0 {
		movie.Rating, movie.Votes = details.VoteAverage, details.VoteCount
	}
	if len(movie.Genres) == 0 {
		ids := make([]int, 0, len(details.Genres))
		for _, genre := range details.Genres {
			ids = append(ids, genre.ID)
		}
		movie.Genres = genreNames(ids, tmdbMovieGenres)
	}
}
