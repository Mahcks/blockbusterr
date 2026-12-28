package integrations

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestTMDBCertificationEnrichment(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/3/movie/10":
			return jsonResponse(http.StatusOK, `{"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG-13"},{"certification":"PG-13"},{"certification":"R"}]},{"iso_3166_1":"GB","release_dates":[{"certification":"12"}]}]}}`), nil
		case "/3/tv/20":
			return jsonResponse(http.StatusOK, `{"content_ratings":{"results":[{"iso_3166_1":"US","rating":"TV-14"}]}}`), nil
		default:
			t.Fatalf("path = %s", request.URL.Path)
			return nil, nil
		}
	})
	movies := []Movie{{IDs: IDs{TMDB: 10}}}
	shows := []Show{{IDs: IDs{TMDB: 20}}}
	if err := client.EnrichMovieCertifications(t.Context(), movies); err != nil {
		t.Fatal(err)
	}
	if err := client.EnrichShowCertifications(t.Context(), shows); err != nil {
		t.Fatal(err)
	}
	if len(movies[0].Certifications) != 3 || movies[0].Certifications[0] != (Certification{Value: "PG-13", Country: "US", Source: "tmdb"}) {
		t.Fatalf("movie certifications = %#v", movies[0].Certifications)
	}
	if len(shows[0].Certifications) != 1 || shows[0].Certifications[0].Value != "TV-14" {
		t.Fatalf("show certifications = %#v", shows[0].Certifications)
	}
}

func TestTMDBShowEnrichmentIsBoundedAndConcurrent(t *testing.T) {
	var active, maximum int32
	client := NewTMDB(TMDBConfig{APIKey: "configured"})
	client.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		current := atomic.AddInt32(&active, 1)
		for {
			observed := atomic.LoadInt32(&maximum)
			if current <= observed || atomic.CompareAndSwapInt32(&maximum, observed, current) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&active, -1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"episode_run_time":[45],"external_ids":{"tvdb_id":123}}`))}, nil
	})

	shows := make([]Show, 20)
	for index := range shows {
		shows[index].IDs.TMDB = index + 1
	}
	if err := client.enrichShows(context.Background(), shows); err != nil {
		t.Fatal(err)
	}

	if maximum <= 1 || maximum > 8 {
		t.Fatalf("maximum concurrent requests = %d, want 2..8", maximum)
	}
	if shows[0].IDs.TVDB != 123 || shows[0].Runtime != 45 {
		t.Fatalf("show was not enriched: %#v", shows[0])
	}
}

func TestTMDBRecommendationsAreOneHopAndDeduplicated(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	var requests atomic.Int32
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		switch request.URL.Path {
		case "/3/movie/30", "/3/movie/40":
			return jsonResponse(http.StatusOK, `{}`), nil
		case "/3/movie/10/recommendations":
			return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"id":10,"title":"Seed"},{"id":30,"title":"Shared"}]}`), nil
		case "/3/movie/20/recommendations":
			return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"id":30,"title":"Shared"},{"id":40,"title":"Unique"}]}`), nil
		default:
			t.Fatalf("unexpected recursive request: %s", request.URL.Path)
			return nil, nil
		}
	})

	movies, err := client.GetMovieRecommendations(t.Context(), []int{10, 20, 10}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 4 || len(movies) != 2 || movies[0].IDs.TMDB != 30 || movies[1].IDs.TMDB != 40 {
		t.Fatalf("requests=%d movies=%#v", requests.Load(), movies)
	}
}

func TestTMDBRecommendationsPaginateUntilLimit(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		page := request.URL.Query().Get("page")
		if page == "1" {
			return jsonResponse(http.StatusOK, `{"page":1,"total_pages":2,"results":[{"id":10},{"id":20,"title":"First"}]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"page":2,"total_pages":2,"results":[{"id":20},{"id":30,"title":"Second"}]}`), nil
	})
	movies, err := client.GetMovieRecommendations(t.Context(), []int{10}, 2)
	if err != nil || len(movies) != 2 || movies[0].IDs.TMDB != 20 || movies[1].IDs.TMDB != 30 {
		t.Fatalf("movies=%#v err=%v", movies, err)
	}
}

func TestTMDBEnrichmentFailureIsExplicit(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusTooManyRequests, `{}`), nil
	})
	if err := client.EnrichShowCertifications(t.Context(), []Show{{IDs: IDs{TMDB: 20}}}); err == nil {
		t.Fatal("expected enrichment error")
	}
}

func TestTMDBMovieMetadataAcrossSources(t *testing.T) {
	for _, source := range []string{"chart", "recommendations", "list", "watchlist"} {
		t.Run(source, func(t *testing.T) {
			client := NewTMDB(TMDBConfig{APIKey: "key", SessionID: "session", AccountID: 1})
			client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/3/movie/42" {
					return jsonResponse(http.StatusOK, `{"runtime":112,"origin_country":["US","CA"],"imdb_id":"tt42"}`), nil
				}
				return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"media_type":"movie","id":42,"title":"Movie"}]}`), nil
			})
			var movies []Movie
			var err error
			switch source {
			case "chart":
				movies, err = client.getMovies(t.Context(), "/movie/popular", 1)
			case "recommendations":
				movies, err = client.GetMovieRecommendations(t.Context(), []int{1}, 1)
			default:
				var items TMDBListItems
				items, err = client.GetListItems(t.Context(), "1", source == "watchlist", "movie", 1)
				movies = items.Movies
			}
			if err != nil || len(movies) != 1 {
				t.Fatalf("movies=%v err=%v", movies, err)
			}
			if movies[0].Runtime != 112 || movies[0].Country != "us" || movies[0].IDs.IMDB != "tt42" {
				t.Fatalf("metadata missing: %+v", movies[0])
			}
		})
	}
}

func TestTMDBMovieMetadataFailureIsExplicit(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/3/movie/42" {
			return jsonResponse(http.StatusServiceUnavailable, `{}`), nil
		}
		return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"id":42}]}`), nil
	})
	if _, err := client.getMovies(t.Context(), "/movie/popular", 1); err == nil {
		t.Fatal("missing metadata silently accepted")
	}
}

func TestTMDBShowCountryAcrossSources(t *testing.T) {
	for _, source := range []string{"chart", "recommendations", "list", "watchlist"} {
		t.Run(source, func(t *testing.T) {
			client := NewTMDB(TMDBConfig{APIKey: "key", SessionID: "session", AccountID: 1})
			client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/3/tv/42" {
					return jsonResponse(http.StatusOK, `{}`), nil
				}
				return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"media_type":"tv","id":42,"name":"Show","origin_country":["US","GB"]}]}`), nil
			})
			var shows []Show
			var err error
			switch source {
			case "chart":
				shows, err = client.getShows(t.Context(), "/tv/popular", 1)
			case "recommendations":
				shows, err = client.GetShowRecommendations(t.Context(), []int{1}, 1)
			default:
				var items TMDBListItems
				items, err = client.GetListItems(t.Context(), "1", source == "watchlist", "show", 1)
				shows = items.Shows
			}
			if err != nil || len(shows) != 1 {
				t.Fatalf("shows=%v err=%v", shows, err)
			}
			if shows[0].Country != "us" {
				t.Fatalf("country=%q, want primary country us", shows[0].Country)
			}
		})
	}
}

func TestTMDBCertificationEnrichmentReportsEachFailure(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/3/movie/404" {
			return jsonResponse(http.StatusNotFound, `{"status_code":34}`), nil
		}
		return jsonResponse(http.StatusOK, `{"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}}`), nil
	})
	movies := []Movie{{IDs: IDs{TMDB: 10}}, {IDs: IDs{TMDB: 404}}, {IDs: IDs{TMDB: 11}}}
	err := client.EnrichMovieCertifications(t.Context(), movies)
	partial, ok := err.(*PartialLookupError)
	if !ok || partial.Failed != 1 || partial.Titles != 3 || !IsPartialLookup(err) {
		t.Fatalf("error = %#v, want a partial failure of 1 in 3", err)
	}
	if len(movies[0].Certifications) != 1 || len(movies[1].Certifications) != 0 || len(movies[2].Certifications) != 1 {
		t.Fatalf("certifications = %+v; found titles should keep theirs", movies)
	}
}

// TestTMDBDiscoveryKeepsTitlesWhoseDetailsFail covers the trending, popular
// and recommendation lists, which look up every title's details while
// listing: one failed lookup must not drop the list.
func TestTMDBDiscoveryKeepsTitlesWhoseDetailsFail(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/3/trending/movie/day":
			return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"id":10,"title":"Found"},{"id":503,"title":"Unavailable"}]}`), nil
		case "/3/movie/503":
			return jsonResponse(http.StatusServiceUnavailable, `{"status_code":11}`), nil
		}
		return jsonResponse(http.StatusOK, `{"runtime":100,"imdb_id":"tt0000010"}`), nil
	})
	movies, err := client.GetTrendingMovies(t.Context(), 10)
	if !IsPartialLookup(err) {
		t.Fatalf("error = %v, want a partial lookup failure", err)
	}
	if len(movies) != 2 || movies[0].Runtime != 100 || movies[1].Title != "Unavailable" || movies[1].Runtime != 0 {
		t.Fatalf("movies = %+v; both should be listed, only the found one with details", movies)
	}

	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/3/trending/movie/day" {
			return jsonResponse(http.StatusOK, `{"page":1,"total_pages":1,"results":[{"id":10},{"id":11}]}`), nil
		}
		return jsonResponse(http.StatusUnauthorized, `{"status_code":7}`), nil
	})
	if _, err := client.GetTrendingMovies(t.Context(), 10); err == nil || IsPartialLookup(err) {
		t.Fatalf("every lookup failing = %v, want a full failure", err)
	}
}

// TestCertificationRetryOfAFailedTitleIsPartial covers the certification step
// after a TMDB list: only the title whose lookup already failed is looked up
// again, and its failing again is partial because the others have theirs.
func TestCertificationRetryOfAFailedTitleIsPartial(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusServiceUnavailable, `{"status_code":11}`), nil
	})
	found := []Certification{{Value: "R", Country: "US", Source: "tmdb"}}
	movies := []Movie{{IDs: IDs{TMDB: 1}, Certifications: found}, {IDs: IDs{TMDB: 2}}, {IDs: IDs{TMDB: 3}, Certifications: found}}
	if err := client.EnrichMovieCertifications(t.Context(), movies); !IsPartialLookup(err) {
		t.Fatalf("error = %v, want partial: two of three titles have certifications", err)
	}
	shows := []Show{{IDs: IDs{TMDB: 1}, Certifications: found}, {IDs: IDs{TMDB: 2}}}
	if err := client.EnrichShowCertifications(t.Context(), shows); !IsPartialLookup(err) {
		t.Fatalf("show error = %v, want partial", err)
	}
	if err := client.EnrichMovieCertifications(t.Context(), []Movie{{IDs: IDs{TMDB: 2}}, {IDs: IDs{TMDB: 4}}}); err == nil || IsPartialLookup(err) {
		t.Fatalf("no title with certifications = %v, want a full failure", err)
	}
}

func TestTMDBGetUpcomingMovies(t *testing.T) {
	client := NewTMDB(TMDBConfig{APIKey: "key"})
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/3/movie/upcoming":
			if request.URL.Query().Get("page") == "1" {
				return jsonResponse(http.StatusOK, `{"page":1,"total_pages":2,"results":[{"id":10,"title":"Upcoming One","release_date":"2026-06-01","genre_ids":[878],"original_language":"en","vote_average":7.2,"vote_count":50}]}`), nil
			}
			return jsonResponse(http.StatusOK, `{"page":2,"total_pages":2,"results":[{"id":20,"title":"Upcoming Two","release_date":"2026-07-01","genre_ids":[28],"original_language":"en","vote_average":6.8,"vote_count":20},{"id":30,"title":"Upcoming Three"}]}`), nil
		case "/3/movie/10":
			return jsonResponse(http.StatusOK, `{"runtime":118,"origin_country":["US"],"imdb_id":"tt0000010"}`), nil
		case "/3/movie/20":
			return jsonResponse(http.StatusOK, `{"runtime":104,"origin_country":["GB"],"imdb_id":"tt0000020"}`), nil
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
			return nil, nil
		}
	})

	movies, err := client.GetUpcomingMovies(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 2 {
		t.Fatalf("len(movies) = %d, want 2", len(movies))
	}
	if movies[0].IDs.TMDB != 10 || movies[0].Title != "Upcoming One" || movies[0].Year != 2026 || movies[0].Runtime != 118 || movies[0].IDs.IMDB != "tt0000010" {
		t.Fatalf("movies[0] = %+v", movies[0])
	}
	if movies[1].IDs.TMDB != 20 || movies[1].Title != "Upcoming Two" || movies[1].Country != "gb" {
		t.Fatalf("movies[1] = %+v", movies[1])
	}
}
