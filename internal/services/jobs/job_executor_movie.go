package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2/log"
	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/filters"
	"github.com/mahcks/blockbusterr/internal/integrations"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

// MovieJobExecutor handles execution of movie jobs with unified logic
type MovieJobExecutor struct {
	Config        *config.Config
	Database      *database.Database
	DryRun        bool
	lastDecisions *JobRunDecisions // Store last run decisions for API access
	currentRunID  int64
	discovery     *DiscoveryClient
	selection     map[string]ScoreInfo
}

// Execute runs a movie job with the given configuration and fetcher function
func (e *MovieJobExecutor) Execute(
	ctx context.Context,
	jobConfig JobConfig,
	fetcher MovieFetcher,
) error {
	jobLabel := FormatJobLabel(jobConfig.JobID, jobConfig.JobName)
	if e.DryRun {
		log.Infof("Starting %s job (DRY RUN)", jobLabel)
	} else {
		log.Infof("Starting %s job", jobLabel)
	}

	if e.Database != nil {
		runID, err := e.Database.StartJobRun(jobConfig.JobID, jobConfig.JobName, jobConfig.MediaType, jobConfig.Mode, time.Now())
		if err != nil {
			log.Warnf("Failed to create job run for %s: %v", jobLabel, err)
		} else {
			e.currentRunID = runID
			defer func() { e.currentRunID = 0 }()
			defer failRunOnPanic(e.Database, runID)
		}
	}

	discoveryClient := e.discovery
	if discoveryClient == nil {
		var err error
		discoveryClient, err = NewDiscoveryClient(e.Config, jobConfig.Source)
		if err != nil {
			log.Errorf("Failed to configure discovery source for %s: %v", jobLabel, err)
			if e.Database != nil && e.currentRunID > 0 {
				_ = e.Database.CompleteJobRun(e.currentRunID, time.Now(), string(enums.JobRunStatusFailed), 0, 0, 0, 0, 0, 0, 1, err.Error())
			}
			return err
		}
	}

	// Fetch movies using the provided fetcher
	movies, err := fetcher(ctx, discoveryClient, jobConfig.Limit, jobConfig.Period)
	if err != nil {
		log.Errorf("Failed to fetch %s from %s: %v", jobLabel, discoveryClient.Source(), err)
		if e.Database != nil {
			_ = e.Database.LogActivity(database.ActivityLog{
				Timestamp: time.Now(),
				JobID:     jobConfig.JobID,
				RunID:     e.currentRunID,
				JobType:   jobConfig.JobName,
				MediaType: "movie",
				Title:     jobLabel,
				Status:    string(enums.ActivityStatusFailed),
				Message:   fmt.Sprintf("Failed to fetch from %s: %v", discoveryClient.Source(), err),
			})
		}
		if e.Database != nil && e.currentRunID > 0 {
			_ = e.Database.CompleteJobRun(e.currentRunID, time.Now(), string(enums.JobRunStatusFailed), 0, 0, 0, 0, 0, 0, 1, err.Error())
		}
		return err
	}
	if err := enrichMovieCertifications(ctx, e.Config, movies); err != nil {
		err = fmt.Errorf("failed to enrich movie certifications: %w", err)
		if e.Database != nil && e.currentRunID > 0 {
			_ = e.Database.CompleteJobRun(e.currentRunID, time.Now(), string(enums.JobRunStatusFailed), len(movies), 0, 0, 0, 0, 0, 1, err.Error())
		}
		return err
	}

	log.Infof("Found %d movies from %s for %s", len(movies), discoveryClient.Source(), jobLabel)

	// Initialize decision tracking for this run
	runDecisions := &JobRunDecisions{
		JobName:    jobConfig.JobName,
		RunTime:    time.Now(),
		TotalFound: len(movies),
		Decisions:  make([]ContentDecision, 0),
	}
	e.lastDecisions = runDecisions

	// Apply filters with detailed decision tracking
	filteredMovies, scoreMap, movieDecisions := e.evaluateMoviesWithDecisions(ctx, movies, jobConfig)
	if e.selection != nil {
		selected := filteredMovies[:0]
		for _, movie := range filteredMovies {
			key := integrations.MovieKey(movie.IDs)
			if score, ok := e.selection[key]; ok {
				selected = append(selected, movie)
				scoreMap[key] = score
			} else {
				e.skipMovieDelivery(jobConfig, movie, scoreMap, "Displaced by ranked selection")
			}
		}
		filteredMovies = selected
	}
	runDecisions.Decisions = movieDecisions
	runDecisions.PassedFilters = len(filteredMovies)

	// Route to appropriate handler based on mode
	var executionErr error
	if ctx.Err() != nil {
		executionErr = ctx.Err()
	} else if jobConfig.Mode == "jellyseerr" {
		executionErr = e.executeMoviesJellyseerr(ctx, jobConfig, filteredMovies, scoreMap)
	} else {
		executionErr = e.executeMoviesDirect(ctx, jobConfig, filteredMovies, scoreMap)
	}
	if executionErr == nil {
		executionErr = ctx.Err()
	}
	if executionErr != nil {
		if e.Database != nil && e.currentRunID > 0 {
			_ = e.Database.CompleteJobRun(e.currentRunID, time.Now(), string(enums.JobRunStatusFailed), runDecisions.TotalFound, runDecisions.PassedFilters, runDecisions.Added, runDecisions.Requested, runDecisions.Skipped, runDecisions.TotalFound-runDecisions.PassedFilters, max(1, runDecisions.Failed), executionErr.Error())
		}
		return executionErr
	}

	// Mark run as completed and update final stats
	runDecisions.Rejected = runDecisions.TotalFound - runDecisions.PassedFilters
	runDecisions.Completed = true
	if e.Database != nil && e.currentRunID > 0 {
		_ = e.Database.CompleteJobRun(
			e.currentRunID,
			time.Now(),
			string(enums.JobRunStatusCompleted),
			runDecisions.TotalFound,
			runDecisions.PassedFilters,
			runDecisions.Added,
			runDecisions.Requested,
			runDecisions.Skipped,
			runDecisions.Rejected,
			runDecisions.Failed,
			"",
		)
	}
	return nil
}

// executeMoviesDirect adds movies directly to Radarr
func (e *MovieJobExecutor) executeMoviesDirect(
	ctx context.Context,
	jobConfig JobConfig,
	movies []integrations.Movie,
	scoreMap map[string]ScoreInfo,
) error {
	jobLabel := FormatJobLabel(jobConfig.JobID, jobConfig.JobName)
	radarrClient := integrations.NewRadarr(integrations.RadarrConfig{
		BaseURL: e.Config.Radarr.URL,
		APIKey:  e.Config.Radarr.APIKey,
	})

	// Get existing movies from Radarr for deduplication
	existingMovies, err := radarrClient.GetMovies(ctx)
	if err != nil {
		log.Errorf("Failed to fetch existing movies from Radarr: %v", err)
		return fmt.Errorf("failed to fetch existing movies from Radarr: %w", err)
	}

	// Create a map of existing TMDB IDs for fast lookup
	existingTMDBIDs := make(map[int]bool)
	for _, movie := range existingMovies {
		existingTMDBIDs[movie.TmdbID] = true
	}

	// Add new movies to Radarr
	added := 0
	skipped := 0
	failed := 0
	budget := newDeliveryBudget(e.Config, e.Database, jobConfig.JobID, e.currentRunID, jobConfig.DeliveryLimit, e.DryRun)

	for _, movie := range movies {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Skip if movie already exists in Radarr
		if existingTMDBIDs[movie.IDs.TMDB] {
			log.Debugf("Skipping '%s (%d)' - already in Radarr", movie.Title, movie.Year)
			e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusSkipped, "Already in Radarr")
			if e.Database != nil {
				posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
				scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
				filterDetails := e.getFilterDetailsForMovie(movie.IDs)
				err := e.Database.LogActivity(database.ActivityLog{
					Timestamp:     time.Now(),
					JobID:         jobConfig.JobID,
					RunID:         e.currentRunID,
					JobType:       jobConfig.JobName,
					MediaType:     "movie",
					Title:         movie.Title,
					Year:          movie.Year,
					Language:      movie.Language,
					TMDBID:        movie.IDs.TMDB,
					IMDBID:        movie.IDs.IMDB,
					PosterURL:     posterURL,
					Score:         scoreInfo.Score,
					Rank:          scoreInfo.Rank,
					Status:        string(enums.ActivityStatusSkipped),
					Message:       "Already in Radarr",
					FilterDetails: filterDetails,
				})
				if err != nil {
					slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
				}
			}
			skipped++
			continue
		}
		repeatReason, repeatErr := repeatSkipReason(e.Config, e.Database, jobConfig.RepeatPolicy, "movie", movie.IDs.TMDB, 0, time.Now())
		if repeatErr != nil {
			return fmt.Errorf("failed to check movie delivery history: %w", repeatErr)
		}
		if repeatReason != "" {
			e.skipMovieDelivery(jobConfig, movie, scoreMap, repeatReason)
			skipped++
			continue
		}

		minAvail := jobConfig.MinimumAvailability
		if minAvail == "" {
			minAvail = e.Config.Radarr.MinimumAvailability
		}
		if minAvail == "" {
			minAvail = "announced"
		}

		// Determine Radarr monitor setting - check job-specific, then global, then default to "movieOnly"
		monitorSetting := jobConfig.Monitor
		if monitorSetting == "" {
			monitorSetting = e.Config.Radarr.Monitor
		}
		if monitorSetting == "" {
			monitorSetting = "movieOnly"
		}

		// Determine if movie should be monitored based on monitor setting
		monitored := monitorSetting != "none"

		// Create movie object for Radarr
		radarrMovie := integrations.RadarrMovie{
			Title:               movie.Title,
			Year:                movie.Year,
			TmdbID:              movie.IDs.TMDB,
			QualityProfileID:    e.Config.Radarr.QualityProfile,
			Monitored:           monitored,
			MinimumAvailability: minAvail,
			RootFolderPath:      e.Config.Radarr.RootFolder,
			AddOptions: &integrations.RadarrAddOptions{
				SearchForMovie: monitored, // Only search if monitoring
				Monitor:        monitorSetting,
			},
		}

		reservationID, allowed, reason := budget.reserve("movie")
		if !allowed {
			e.skipMovieDelivery(jobConfig, movie, scoreMap, reason)
			skipped++
			continue
		}

		// Add movie to Radarr (or simulate in dry-run mode)
		if e.DryRun {
			log.Infof("[DRY RUN] Would add %s movie '%s (%d)' to Radarr", jobLabel, movie.Title, movie.Year)
			e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusAdded, "[DRY RUN] Would be added to Radarr")
			if e.Database != nil {
				posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
				scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
				filterDetails := e.getFilterDetailsForMovie(movie.IDs)
				err := e.Database.LogActivity(database.ActivityLog{
					Timestamp:     time.Now(),
					JobID:         jobConfig.JobID,
					RunID:         e.currentRunID,
					JobType:       jobConfig.JobName,
					MediaType:     "movie",
					Title:         movie.Title,
					Year:          movie.Year,
					Language:      movie.Language,
					TMDBID:        movie.IDs.TMDB,
					IMDBID:        movie.IDs.IMDB,
					PosterURL:     posterURL,
					Score:         scoreInfo.Score,
					Rank:          scoreInfo.Rank,
					Status:        string(enums.ActivityStatusAdded),
					Message:       "[DRY RUN] Would be added to Radarr",
					FilterDetails: filterDetails,
				})
				if err != nil {
					slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
				}
			}
			added++
		} else {
			addedMovie, err := radarrClient.AddMovie(ctx, radarrMovie)
			if err != nil {
				budget.releaseRejected(reservationID, err)
				// Check if it's a duplicate error
				if integrations.IsDuplicateError(err) {
					log.Debugf("Movie '%s (%d)' already exists in Radarr", movie.Title, movie.Year)
					e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusSkipped, "Already in Radarr")
					if e.Database != nil {
						posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
						scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
						filterDetails := e.getFilterDetailsForMovie(movie.IDs)
						err := e.Database.LogActivity(database.ActivityLog{
							Timestamp:     time.Now(),
							JobID:         jobConfig.JobID,
							RunID:         e.currentRunID,
							JobType:       jobConfig.JobName,
							MediaType:     "movie",
							Title:         movie.Title,
							Year:          movie.Year,
							Language:      movie.Language,
							TMDBID:        movie.IDs.TMDB,
							IMDBID:        movie.IDs.IMDB,
							PosterURL:     posterURL,
							Score:         scoreInfo.Score,
							Rank:          scoreInfo.Rank,
							Status:        string(enums.ActivityStatusSkipped),
							Message:       "Already in Radarr",
							FilterDetails: filterDetails,
						})
						if err != nil {
							slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
						}
					}
					skipped++
				} else {
					log.Errorf("Failed to add movie '%s (%d)' to Radarr: %v", movie.Title, movie.Year, err)
					failed++
					// Log failure to database
					if e.Database != nil {
						scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
						err := e.Database.LogActivity(database.ActivityLog{
							Timestamp: time.Now(),
							JobID:     jobConfig.JobID,
							RunID:     e.currentRunID,
							JobType:   jobConfig.JobName,
							MediaType: "movie",
							Title:     movie.Title,
							Year:      movie.Year,
							Language:  movie.Language,
							TMDBID:    movie.IDs.TMDB,
							IMDBID:    movie.IDs.IMDB,
							Score:     scoreInfo.Score,
							Rank:      scoreInfo.Rank,
							Status:    string(enums.ActivityStatusFailed),
							Message:   err.Error(),
						})
						if err != nil {
							slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
						}
					}
				}
				continue
			}

			log.Infof("Added %s movie '%s (%d)' to Radarr (ID: %d)", jobLabel, addedMovie.Title, addedMovie.Year, addedMovie.ID)
			e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusAdded, "Added to Radarr")
			added++

			// Log success to database
			if e.Database != nil {
				posterURL := GetTMDBPosterURL(e.Config, addedMovie.TmdbID, "movie")
				scoreInfo := scoreMap[integrations.MovieKey(integrations.IDs{TMDB: addedMovie.TmdbID})]
				err := e.Database.LogActivity(database.ActivityLog{
					Timestamp: time.Now(),
					JobID:     jobConfig.JobID,
					RunID:     e.currentRunID,
					JobType:   jobConfig.JobName,
					MediaType: "movie",
					Title:     addedMovie.Title,
					Year:      addedMovie.Year,
					Language:  movie.Language,
					TMDBID:    addedMovie.TmdbID,
					IMDBID:    addedMovie.ImdbID,
					PosterURL: posterURL,
					Score:     scoreInfo.Score,
					Rank:      scoreInfo.Rank,
					Status:    string(enums.ActivityStatusAdded),
				})
				if err != nil {
					slog.Error("Failed to log activity for movie", "title", addedMovie.Title, "year", addedMovie.Year, "err", err)
				}
			}
		}

		// Mark as existing to avoid duplicates within this job run
		existingTMDBIDs[movie.IDs.TMDB] = true
	}

	log.Infof("%s job completed - Added: %d, Skipped: %d, Failed: %d", jobConfig.JobName, added, skipped, failed)
	return nil
}

// executeMoviesJellyseerr requests movies via Jellyseerr
func (e *MovieJobExecutor) executeMoviesJellyseerr(
	ctx context.Context,
	jobConfig JobConfig,
	movies []integrations.Movie,
	scoreMap map[string]ScoreInfo,
) error {
	jellyseerrClient := integrations.NewJellyseerr(integrations.JellyseerrConfig{
		URL:             e.Config.Jellyseerr.URL,
		APIKey:          e.Config.Jellyseerr.APIKey,
		UserID:          e.Config.Jellyseerr.UserID,
		RequestEmail:    e.Config.Jellyseerr.RequestCredentials.Email,
		RequestPassword: e.Config.Jellyseerr.RequestCredentials.Password,
	})

	// Request new movies via Jellyseerr
	requested := 0
	skipped := 0
	failed := 0
	budget := newDeliveryBudget(e.Config, e.Database, jobConfig.JobID, e.currentRunID, jobConfig.DeliveryLimit, e.DryRun)
	// Set once Jellyseerr / Seerr stops answering or rejects the key. Each
	// further request would wait out the same timeout, so the rest of the run
	// is recorded as failed without asking again.
	var seerrDown error

	for _, movie := range movies {
		if ctx.Err() != nil {
			return nil
		}
		if seerrDown != nil {
			e.failMovieDelivery(jobConfig, movie, scoreMap, seerrDownReason(seerrDown))
			failed++
			continue
		}
		// Check if movie already exists in Jellyseerr
		mediaInfo, err := jellyseerrClient.GetMovieInfoContext(ctx, movie.IDs.TMDB)
		if err != nil && integrations.IsServiceDown(err) && ctx.Err() == nil {
			seerrDown = err
			log.Errorf("Jellyseerr / Seerr is unavailable, so the rest of '%s' is not requested: %v", jobConfig.JobName, err)
			e.failMovieDelivery(jobConfig, movie, scoreMap, seerrDownReason(err))
			failed++
			continue
		}
		if err != nil {
			log.Debugf("Failed to check Jellyseerr status for '%s (%d)': %v", movie.Title, movie.Year, err)
		} else if mediaInfo.HasMediaInfo() {
			log.Debugf("Skipping '%s (%d)' - already requested/available in Jellyseerr", movie.Title, movie.Year)
			e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusSkipped, "Already in Jellyseerr")
			if e.Database != nil {
				posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
				scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
				filterDetails := e.getFilterDetailsForMovie(movie.IDs)
				err := e.Database.LogActivity(database.ActivityLog{
					Timestamp:     time.Now(),
					JobID:         jobConfig.JobID,
					RunID:         e.currentRunID,
					JobType:       jobConfig.JobName,
					MediaType:     "movie",
					Title:         movie.Title,
					Year:          movie.Year,
					Language:      movie.Language,
					TMDBID:        movie.IDs.TMDB,
					IMDBID:        movie.IDs.IMDB,
					PosterURL:     posterURL,
					Score:         scoreInfo.Score,
					Rank:          scoreInfo.Rank,
					Status:        string(enums.ActivityStatusSkipped),
					Message:       "Already in Jellyseerr",
					FilterDetails: filterDetails,
				})
				if err != nil {
					slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
				}
			}
			skipped++
			continue
		}
		repeatReason, repeatErr := repeatSkipReason(e.Config, e.Database, jobConfig.RepeatPolicy, "movie", movie.IDs.TMDB, 0, time.Now())
		if repeatErr != nil {
			return fmt.Errorf("failed to check movie delivery history: %w", repeatErr)
		}
		if repeatReason != "" {
			e.skipMovieDelivery(jobConfig, movie, scoreMap, repeatReason)
			skipped++
			continue
		}

		reservationID, allowed, reason := budget.reserve("movie")
		if !allowed {
			e.skipMovieDelivery(jobConfig, movie, scoreMap, reason)
			skipped++
			continue
		}

		// Request movie via Jellyseerr (or simulate in dry-run mode)
		if e.DryRun {
			log.Infof("[DRY RUN] Would request %s movie '%s (%d)' via Jellyseerr", jobConfig.JobName, movie.Title, movie.Year)
			e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusRequested, "[DRY RUN] Would be requested")
			if e.Database != nil {
				posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
				scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
				filterDetails := e.getFilterDetailsForMovie(movie.IDs)
				err := e.Database.LogActivity(database.ActivityLog{
					Timestamp:     time.Now(),
					JobID:         jobConfig.JobID,
					RunID:         e.currentRunID,
					JobType:       jobConfig.JobName,
					MediaType:     "movie",
					Title:         movie.Title,
					Year:          movie.Year,
					Language:      movie.Language,
					TMDBID:        movie.IDs.TMDB,
					IMDBID:        movie.IDs.IMDB,
					PosterURL:     posterURL,
					Score:         scoreInfo.Score,
					Rank:          scoreInfo.Rank,
					Status:        string(enums.ActivityStatusRequested),
					Message:       "[DRY RUN] Would be requested via Jellyseerr",
					FilterDetails: filterDetails,
				})
				if err != nil {
					slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
				}
			}
			requested++
		} else {
			result, err := jellyseerrClient.RequestMovieContext(ctx, movie.IDs.TMDB)
			if err != nil {
				budget.releaseRejected(reservationID, err)
				// Check if it's a duplicate error
				if integrations.IsDuplicateError(err) {
					log.Debugf("Movie '%s (%d)' already requested in Jellyseerr", movie.Title, movie.Year)
					e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusSkipped, "Already requested")
					if e.Database != nil {
						posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
						scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
						filterDetails := e.getFilterDetailsForMovie(movie.IDs)
						err := e.Database.LogActivity(database.ActivityLog{
							Timestamp:     time.Now(),
							JobID:         jobConfig.JobID,
							RunID:         e.currentRunID,
							JobType:       jobConfig.JobName,
							MediaType:     "movie",
							Title:         movie.Title,
							Year:          movie.Year,
							Language:      movie.Language,
							TMDBID:        movie.IDs.TMDB,
							IMDBID:        movie.IDs.IMDB,
							PosterURL:     posterURL,
							Score:         scoreInfo.Score,
							Rank:          scoreInfo.Rank,
							Status:        string(enums.ActivityStatusSkipped),
							Message:       "Already requested",
							FilterDetails: filterDetails,
						})
						if err != nil {
							slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
						}
					}
					skipped++
				} else {
					// Only a request that got no answer: a 401 or 403 here can be
					// one request's own refusal, such as a user's quota.
					if integrations.IsUnreachable(err) && ctx.Err() == nil {
						seerrDown = err
					}
					log.Errorf("Failed to request movie '%s (%d)' via Jellyseerr: %v", movie.Title, movie.Year, err)
					e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusFailed, err.Error())
					failed++
					// Log failure to database
					if e.Database != nil {
						scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
						filterDetails := e.getFilterDetailsForMovie(movie.IDs)
						err := e.Database.LogActivity(database.ActivityLog{
							Timestamp:     time.Now(),
							JobID:         jobConfig.JobID,
							RunID:         e.currentRunID,
							JobType:       jobConfig.JobName,
							MediaType:     "movie",
							Title:         movie.Title,
							Year:          movie.Year,
							Language:      movie.Language,
							TMDBID:        movie.IDs.TMDB,
							IMDBID:        movie.IDs.IMDB,
							Score:         scoreInfo.Score,
							Rank:          scoreInfo.Rank,
							Status:        string(enums.ActivityStatusFailed),
							Message:       err.Error(),
							FilterDetails: filterDetails,
						})
						if err != nil {
							slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
						}
					}
				}
				continue
			}

			if result.IsAlreadyRequested() {
				budget.release(reservationID)
				log.Debugf("Movie '%s (%d)' already requested in Jellyseerr", movie.Title, movie.Year)
				e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusSkipped, "Already requested")
				if e.Database != nil {
					posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
					scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
					filterDetails := e.getFilterDetailsForMovie(movie.IDs)
					err := e.Database.LogActivity(database.ActivityLog{
						Timestamp:     time.Now(),
						JobID:         jobConfig.JobID,
						RunID:         e.currentRunID,
						JobType:       jobConfig.JobName,
						MediaType:     "movie",
						Title:         movie.Title,
						Year:          movie.Year,
						Language:      movie.Language,
						TMDBID:        movie.IDs.TMDB,
						IMDBID:        movie.IDs.IMDB,
						PosterURL:     posterURL,
						Score:         scoreInfo.Score,
						Rank:          scoreInfo.Rank,
						Status:        string(enums.ActivityStatusSkipped),
						Message:       "Already requested",
						FilterDetails: filterDetails,
					})
					if err != nil {
						slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
					}
				}
				skipped++
			} else {
				log.Infof("Requested %s movie '%s (%d)' via Jellyseerr (Request ID: %d)", jobConfig.JobName, movie.Title, movie.Year, result.ID)
				e.updateDecisionOutcome(movie.IDs, enums.ActivityStatusRequested, fmt.Sprintf("Jellyseerr request ID: %d", result.ID))
				requested++

				// Log success to database
				if e.Database != nil {
					posterURL := GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
					scoreInfo := scoreMap[integrations.MovieKey(movie.IDs)]
					filterDetails := e.getFilterDetailsForMovie(movie.IDs)
					err := e.Database.LogActivity(database.ActivityLog{
						Timestamp:     time.Now(),
						JobID:         jobConfig.JobID,
						RunID:         e.currentRunID,
						JobType:       jobConfig.JobName,
						MediaType:     "movie",
						Title:         movie.Title,
						Year:          movie.Year,
						Language:      movie.Language,
						TMDBID:        movie.IDs.TMDB,
						IMDBID:        movie.IDs.IMDB,
						PosterURL:     posterURL,
						Score:         scoreInfo.Score,
						Rank:          scoreInfo.Rank,
						Status:        string(enums.ActivityStatusRequested),
						Message:       fmt.Sprintf("Jellyseerr request ID: %d", result.ID),
						FilterDetails: filterDetails,
					})
					if err != nil {
						slog.Error("Failed to log activity for movie", "title", movie.Title, "year", movie.Year, "err", err)
					}
				}
			}
		}
	}

	log.Infof("'%s (%s)' job completed - Requested: %d, Skipped: %d, Failed: %d", jobConfig.JobName, jobConfig.JobID, requested, skipped, failed)
	if seerrDown != nil {
		return seerrDownError{cause: seerrDown}
	}
	return nil
}

// evaluateMoviesWithDecisions evaluates all movies through filters and scoring, tracking detailed decisions
func (e *MovieJobExecutor) evaluateMoviesWithDecisions(
	ctx context.Context,
	movies []integrations.Movie,
	jobConfig JobConfig,
) ([]integrations.Movie, map[string]ScoreInfo, []ContentDecision) {
	decisions := make([]ContentDecision, 0, len(movies))
	passedMovies := make([]integrations.Movie, 0)

	// Evaluate each movie through filters
	for _, movie := range movies {
		if ctx.Err() != nil {
			break
		}
		decision := ContentDecision{
			Title:       movie.Title,
			Year:        movie.Year,
			Language:    movie.Language,
			MediaType:   "movie",
			TMDBID:      movie.IDs.TMDB,
			IMDBID:      movie.IDs.IMDB,
			Rating:      movie.Rating,
			Votes:       movie.Votes,
			EvaluatedAt: time.Now(),
		}

		// Get poster URL if TMDB ID is available
		if movie.IDs.TMDB > 0 {
			decision.PosterURL = GetTMDBPosterURL(e.Config, movie.IDs.TMDB, "movie")
		}

		// Run through filters and get detailed results
		filterResult := filters.MoviePassesRules(movie, e.Config.Filters.Movies, e.Config.TitleExceptions)
		decision.PassedFilters = filterResult.Passed

		// Convert filter checks
		decision.FilterChecks = make([]FilterCheck, len(filterResult.Checks))
		for i, check := range filterResult.Checks {
			decision.FilterChecks[i] = FilterCheck{
				Name:    check.Name,
				Passed:  check.Passed,
				Message: check.Message,
			}
		}

		if filterResult.Passed {
			passedMovies = append(passedMovies, movie)
			decision.Action = "passed_filters"
			decision.ActionReason = filters.Explain(filterResult)

			log.Debugf("'%s (%d)' - PASS all filters (rating: %.1f)", movie.Title, movie.Year, movie.Rating)
		} else {
			decision.Action = string(enums.ActivityStatusRejected)
			decision.ActionReason = filters.Explain(filterResult)

			log.Debugf("'%s (%d)' - FAIL: %s", movie.Title, movie.Year, filterResult.Reason)
		}

		decisions = append(decisions, decision)
	}

	// Calculate scores and ranks for movies that passed filters
	scoreMap := ScoreAndRankMovies(passedMovies, e.Config)

	// Update decisions with score and rank information
	for i := range decisions {
		if decisions[i].PassedFilters {
			if scoreInfo, ok := scoreMap[integrations.MovieKey(integrations.IDs{TMDB: decisions[i].TMDBID, IMDB: decisions[i].IMDBID})]; ok {
				decisions[i].Score = scoreInfo.Score
				decisions[i].Rank = scoreInfo.Rank
			}
		}
	}

	// Log rejected items to database so they appear in activity log
	if e.Database != nil {
		for _, decision := range decisions {
			if !decision.PassedFilters {
				posterURL := GetTMDBPosterURL(e.Config, decision.TMDBID, "movie")
				err := e.Database.LogActivity(database.ActivityLog{
					Timestamp:     time.Now(),
					JobID:         jobConfig.JobID,
					RunID:         e.currentRunID,
					JobType:       jobConfig.JobName,
					MediaType:     "movie",
					Title:         decision.Title,
					Year:          decision.Year,
					Language:      decision.Language,
					TMDBID:        decision.TMDBID,
					IMDBID:        decision.IMDBID,
					PosterURL:     posterURL,
					Score:         decision.Score,
					Rank:          0, // Not ranked since it didn't pass filters
					Status:        string(enums.ActivityStatusRejected),
					Message:       decision.ActionReason,
					FilterDetails: FilterChecksToJSON(decision.FilterChecks),
				})
				if err != nil {
					slog.Error("Failed to log activity for movie", "title", decision.Title, "year", decision.Year, "err", err)
				}
			}
		}
	}

	log.Infof("Filter evaluation: %d found, %d passed filters, %d rejected",
		len(movies), len(passedMovies), len(movies)-len(passedMovies))

	return passedMovies, scoreMap, decisions
}

// updateDecisionOutcome updates a decision with the final action taken
func (e *MovieJobExecutor) updateDecisionOutcome(ids integrations.IDs, action enums.ActivityStatus, reason string) {
	if e.lastDecisions == nil {
		return
	}

	for i := range e.lastDecisions.Decisions {
		decision := e.lastDecisions.Decisions[i]
		if integrations.MovieKey(integrations.IDs{TMDB: decision.TMDBID, IMDB: decision.IMDBID}) == integrations.MovieKey(ids) {
			e.lastDecisions.Decisions[i].Action = string(action)
			e.lastDecisions.Decisions[i].ActionReason = reason

			// Update summary stats
			switch action {
			case enums.ActivityStatusAdded:
				e.lastDecisions.Added++
			case enums.ActivityStatusRequested:
				e.lastDecisions.Requested++
			case enums.ActivityStatusSkipped:
				e.lastDecisions.Skipped++
			case enums.ActivityStatusFailed:
				e.lastDecisions.Failed++
			}
			break
		}
	}
}

// getFilterDetailsForMovie retrieves the filter checks for a movie from decisions
func (e *MovieJobExecutor) getFilterDetailsForMovie(ids integrations.IDs) string {
	if e.lastDecisions == nil {
		return ""
	}

	for _, decision := range e.lastDecisions.Decisions {
		if integrations.MovieKey(integrations.IDs{TMDB: decision.TMDBID, IMDB: decision.IMDBID}) == integrations.MovieKey(ids) {
			return FilterChecksToJSON(decision.FilterChecks)
		}
	}

	return ""
}
