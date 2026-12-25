package jobs

import (
	"context"
	"log/slog"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/integrations"
)

func enrichMovieCertifications(ctx context.Context, cfg *config.Config, movies []integrations.Movie) error {
	rules := cfg.Filters.Movies
	if cfg.TMDB.APIKey == "" || len(rules.AllowedCertifications)+len(rules.BlockedCertifications) == 0 {
		return nil
	}
	err := integrations.NewTMDB(integrations.TMDBConfig{APIKey: cfg.TMDB.APIKey}).EnrichMovieCertifications(ctx, movies)
	return tolerateLookups(err, "movie")
}

func enrichShowCertifications(ctx context.Context, cfg *config.Config, shows []integrations.Show) error {
	rules := cfg.Filters.Shows
	if cfg.TMDB.APIKey == "" || len(rules.AllowedCertifications)+len(rules.BlockedCertifications) == 0 {
		return nil
	}
	err := integrations.NewTMDB(integrations.TMDBConfig{APIKey: cfg.TMDB.APIKey}).EnrichShowCertifications(ctx, shows)
	return tolerateLookups(err, "show")
}

// tolerateLookups keeps a job running when only some TMDB detail lookups
// failed, such as for a title TMDB has since removed. Those titles keep their
// list details only; with no certification, the rule's unknown-certification
// setting decides them. Any other error, including every lookup failing (a
// bad key or TMDB being down) or the run being canceled, still fails the job.
func tolerateLookups(err error, mediaType string) error {
	if !integrations.IsPartialLookup(err) {
		return err
	}
	slog.Warn("Some TMDB lookups failed; those titles keep only their list details",
		"media_type", mediaType, "error", err)
	return nil
}
