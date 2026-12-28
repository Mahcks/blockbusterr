// Command faketmdb serves the parts of the TMDB API that Blockbusterr uses,
// from a fixed catalog, for the end-to-end tests in tests/e2e.
//
// The catalog uses real TMDB and TVDB IDs, because the Radarr and Sonarr under
// test look titles up by ID on their own metadata servers. Everything else
// (ratings, votes, genres, certifications) is chosen here so a test controls
// what Blockbusterr's rules see.
//
// Tests change what it serves through /_control endpoints:
//
//	POST /_control/reset                     default lists, no failures
//	POST /_control/lists?movies=1,2&shows=3  which titles every list returns
//	POST /_control/fail?movie=ID&status=503  make that title's details fail
//	GET  /_control/requests                  paths requested since reset
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// APIKey is the only key the fake accepts, so a misconfigured key fails the
// way it does against real TMDB.
const APIKey = "e2e-tmdb-key"

type movie struct {
	ID            int      `json:"id"`
	Title         string   `json:"title"`
	ReleaseDate   string   `json:"release_date"`
	GenreIDs      []int    `json:"genre_ids"`
	Language      string   `json:"original_language"`
	VoteAverage   float64  `json:"vote_average"`
	VoteCount     int      `json:"vote_count"`
	Runtime       int      `json:"-"`
	IMDBID        string   `json:"-"`
	Certification string   `json:"-"`
	OriginCountry []string `json:"-"`
}

type show struct {
	ID            int      `json:"id"`
	Name          string   `json:"name"`
	FirstAirDate  string   `json:"first_air_date"`
	GenreIDs      []int    `json:"genre_ids"`
	OriginCountry []string `json:"origin_country"`
	Language      string   `json:"original_language"`
	VoteAverage   float64  `json:"vote_average"`
	VoteCount     int      `json:"vote_count"`
	TVDBID        int      `json:"-"`
	IMDBID        string   `json:"-"`
	Network       string   `json:"-"`
	Rating        string   `json:"-"`
	Runtime       int      `json:"-"`
}

// Movies and Shows are the catalog. The tests in tests/e2e refer to these IDs.
var Movies = map[int]movie{
	603:   {ID: 603, Title: "The Matrix", ReleaseDate: "1999-03-31", GenreIDs: []int{28, 878}, Language: "en", VoteAverage: 8.2, VoteCount: 26000, Runtime: 136, IMDBID: "tt0133093", Certification: "R", OriginCountry: []string{"US"}},
	27205: {ID: 27205, Title: "Inception", ReleaseDate: "2010-07-15", GenreIDs: []int{28, 878, 12}, Language: "en", VoteAverage: 8.4, VoteCount: 37000, Runtime: 148, IMDBID: "tt1375666", Certification: "PG-13", OriginCountry: []string{"US", "GB"}},
	862:   {ID: 862, Title: "Toy Story", ReleaseDate: "1995-11-22", GenreIDs: []int{16, 35, 10751}, Language: "en", VoteAverage: 8.0, VoteCount: 18000, Runtime: 81, IMDBID: "tt0114709", Certification: "G", OriginCountry: []string{"US"}},
	694:   {ID: 694, Title: "The Shining", ReleaseDate: "1980-05-23", GenreIDs: []int{27, 53}, Language: "en", VoteAverage: 8.2, VoteCount: 17000, Runtime: 144, IMDBID: "tt0081505", Certification: "R", OriginCountry: []string{"GB", "US"}},
	11:    {ID: 11, Title: "Star Wars", ReleaseDate: "1977-05-25", GenreIDs: []int{12, 28, 878}, Language: "en", VoteAverage: 3.1, VoteCount: 21000, Runtime: 121, IMDBID: "tt0076759", Certification: "PG", OriginCountry: []string{"US"}},
	120:   {ID: 120, Title: "The Lord of the Rings: The Fellowship of the Ring", ReleaseDate: "2001-12-18", GenreIDs: []int{12, 14, 28}, Language: "en", VoteAverage: 8.4, VoteCount: 26000, Runtime: 179, IMDBID: "tt0120737", Certification: "PG-13", OriginCountry: []string{"NZ", "US"}},
	129:   {ID: 129, Title: "Spirited Away", ReleaseDate: "2001-07-20", GenreIDs: []int{16, 10751, 14}, Language: "ja", VoteAverage: 8.5, VoteCount: 17000, Runtime: 125, IMDBID: "tt0245429", Certification: "PG", OriginCountry: []string{"JP"}},
	// Only TestRepeatPolicyKeepsRemovedTitlesAway lists it, so no earlier test
	// has delivered it.
	194:    {ID: 194, Title: "Amélie", ReleaseDate: "2001-04-25", GenreIDs: []int{35, 10749}, Language: "fr", VoteAverage: 7.9, VoteCount: 12000, Runtime: 122, IMDBID: "tt0211915", Certification: "R", OriginCountry: []string{"FR"}},
	157336: {ID: 157336, Title: "Interstellar", ReleaseDate: "2014-11-05", GenreIDs: []int{12, 18, 878}, Language: "en", VoteAverage: 8.5, VoteCount: 37000, Runtime: 169, IMDBID: "tt0816692", Certification: "PG-13", OriginCountry: []string{"US", "GB"}},
}

var Shows = map[int]show{
	1396:  {ID: 1396, Name: "Breaking Bad", FirstAirDate: "2008-01-20", GenreIDs: []int{18, 80}, OriginCountry: []string{"US"}, Language: "en", VoteAverage: 8.9, VoteCount: 15000, TVDBID: 81189, IMDBID: "tt0903747", Network: "AMC", Rating: "TV-MA", Runtime: 47},
	2316:  {ID: 2316, Name: "The Office", FirstAirDate: "2005-03-24", GenreIDs: []int{35}, OriginCountry: []string{"US"}, Language: "en", VoteAverage: 8.6, VoteCount: 4500, TVDBID: 73244, IMDBID: "tt0386676", Network: "NBC", Rating: "TV-14", Runtime: 22},
	87108: {ID: 87108, Name: "Chernobyl", FirstAirDate: "2019-05-06", GenreIDs: []int{18}, OriginCountry: []string{"US", "GB"}, Language: "en", VoteAverage: 8.7, VoteCount: 6000, TVDBID: 360893, IMDBID: "tt7366338", Network: "HBO", Rating: "TV-MA", Runtime: 65},
	66732: {ID: 66732, Name: "Stranger Things", FirstAirDate: "2016-07-15", GenreIDs: []int{18, 9648, 10765}, OriginCountry: []string{"US"}, Language: "en", VoteAverage: 8.6, VoteCount: 18000, TVDBID: 305288, IMDBID: "tt4574334", Network: "Netflix", Rating: "TV-14", Runtime: 60},
}

// DefaultMovies and DefaultShows are what every list returns after a reset.
var (
	DefaultMovies = []int{603, 27205, 862, 694, 11, 120, 129, 157336}
	DefaultShows  = []int{1396, 2316, 87108, 66732}
)

type server struct {
	mu       sync.Mutex
	movies   []int
	shows    []int
	failing  map[string]int // "movie:ID" or "show:ID" -> HTTP status
	requests []string
}

func newServer() *server {
	s := &server{}
	s.reset()
	return s
}

func (s *server) reset() {
	s.movies = slices.Clone(DefaultMovies)
	s.shows = slices.Clone(DefaultShows)
	s.failing = map[string]int{}
	s.requests = nil
}

func main() {
	addr := ":8080"
	if port := os.Getenv("PORT"); port != "" {
		addr = ":" + port
	}
	s := newServer()
	log.Printf("fake TMDB listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, s))
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/_control/") {
		s.control(w, r)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, r.URL.Path)
	s.mu.Unlock()
	log.Printf("%s %s", r.Method, r.URL.Path)

	if r.URL.Query().Get("api_key") != APIKey && r.Header.Get("Authorization") != "Bearer "+APIKey {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"status_code": 7, "status_message": "Invalid API key: You must be granted a valid key."})
		return
	}

	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "3" {
		notFound(w)
		return
	}
	parts = parts[1:]
	s.mu.Lock()
	movies, shows := slices.Clone(s.movies), slices.Clone(s.shows)
	s.mu.Unlock()

	switch {
	case path(parts, "trending", "movie", "*"), path(parts, "movie", "popular"), path(parts, "movie", "upcoming"):
		writeList(w, pick(Movies, movies))
	case path(parts, "trending", "tv", "*"), path(parts, "tv", "popular"):
		writeList(w, pick(Shows, shows))
	case path(parts, "movie", "*", "recommendations"), path(parts, "tv", "*", "recommendations"):
		writeList(w, []any{})
	case path(parts, "movie", "*"):
		s.movieDetails(w, parts[1])
	case path(parts, "tv", "*"):
		s.showDetails(w, parts[1])
	default:
		notFound(w)
	}
}

func (s *server) movieDetails(w http.ResponseWriter, rawID string) {
	id, _ := strconv.Atoi(rawID)
	if s.failure(w, "movie", id) {
		return
	}
	m, ok := Movies[id]
	if !ok {
		notFound(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": m.ID, "title": m.Title, "release_date": m.ReleaseDate, "runtime": m.Runtime,
		"imdb_id": m.IMDBID, "origin_country": m.OriginCountry, "original_language": m.Language,
		"vote_average": m.VoteAverage, "vote_count": m.VoteCount,
		"release_dates": map[string]any{"results": []any{
			map[string]any{"iso_3166_1": "US", "release_dates": []any{map[string]any{"certification": m.Certification, "type": 3}}},
		}},
	})
}

func (s *server) showDetails(w http.ResponseWriter, rawID string) {
	id, _ := strconv.Atoi(rawID)
	if s.failure(w, "show", id) {
		return
	}
	sh, ok := Shows[id]
	if !ok {
		notFound(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": sh.ID, "name": sh.Name, "first_air_date": sh.FirstAirDate,
		"episode_run_time": []int{sh.Runtime},
		"networks":         []any{map[string]any{"name": sh.Network}},
		"external_ids":     map[string]any{"imdb_id": sh.IMDBID, "tvdb_id": sh.TVDBID},
		"content_ratings": map[string]any{"results": []any{
			map[string]any{"iso_3166_1": "US", "rating": sh.Rating},
		}},
	})
}

func (s *server) failure(w http.ResponseWriter, kind string, id int) bool {
	s.mu.Lock()
	status := s.failing[fmt.Sprintf("%s:%d", kind, id)]
	s.mu.Unlock()
	if status == 0 {
		return false
	}
	writeJSON(w, status, map[string]any{"status_code": 11, "status_message": "Internal error: Something went wrong, contact TMDB."})
	return true
}

func (s *server) control(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	query := r.URL.Query()
	switch r.URL.Path {
	case "/_control/reset":
		s.reset()
	case "/_control/lists":
		var err error
		if query.Has("movies") {
			if s.movies, err = parseIDs(query.Get("movies"), func(id int) bool { _, ok := Movies[id]; return ok }); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		if query.Has("shows") {
			if s.shows, err = parseIDs(query.Get("shows"), func(id int) bool { _, ok := Shows[id]; return ok }); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
	case "/_control/fail":
		status, _ := strconv.Atoi(query.Get("status"))
		if status == 0 {
			status = http.StatusServiceUnavailable
		}
		for _, kind := range []string{"movie", "show"} {
			if query.Has(kind) {
				s.failing[kind+":"+query.Get(kind)] = status
			}
		}
	case "/_control/requests":
		writeJSON(w, http.StatusOK, s.requests)
		return
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseIDs(raw string, known func(int) bool) ([]int, error) {
	ids := []int{}
	for field := range strings.SplitSeq(raw, ",") {
		if field = strings.TrimSpace(field); field == "" {
			continue
		}
		id, err := strconv.Atoi(field)
		if err != nil || !known(id) {
			return nil, fmt.Errorf("unknown catalog id %q", field)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func pick[T any](catalog map[int]T, ids []int) []any {
	items := make([]any, 0, len(ids))
	for _, id := range ids {
		items = append(items, catalog[id])
	}
	return items
}

// path reports whether parts matches pattern, where "*" matches any segment.
func path(parts []string, pattern ...string) bool {
	if len(parts) != len(pattern) {
		return false
	}
	for i := range pattern {
		if pattern[i] != "*" && pattern[i] != parts[i] {
			return false
		}
	}
	return true
}

func writeList[T any](w http.ResponseWriter, results []T) {
	writeJSON(w, http.StatusOK, map[string]any{"page": 1, "total_pages": 1, "total_results": len(results), "results": results})
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"status_code": 34, "status_message": "The resource you requested could not be found."})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
