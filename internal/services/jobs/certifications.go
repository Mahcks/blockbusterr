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
	attempted := 0
	for _, movie := range movies {
		if movie.IDs.TMDB > 0 && len(movie.Certifications) == 0 {
			attempted++
		}
	}
	err := integrations.NewTMDB(integrations.TMDBConfig{APIKey: cfg.TMDB.APIKey}).EnrichMovieCertifications(ctx, movies)
	return tolerateLookupFailures(ctx, err, attempted, "movie")
}

func enrichShowCertifications(ctx context.Context, cfg *config.Config, shows []integrations.Show) error {
	rules := cfg.Filters.Shows
	if cfg.TMDB.APIKey == "" || len(rules.AllowedCertifications)+len(rules.BlockedCertifications) == 0 {
		return nil
	}
	attempted := 0
	for _, show := range shows {
		if show.IDs.TMDB > 0 && len(show.Certifications) == 0 {
			attempted++
		}
	}
	err := integrations.NewTMDB(integrations.TMDBConfig{APIKey: cfg.TMDB.APIKey}).EnrichShowCertifications(ctx, shows)
	return tolerateLookupFailures(ctx, err, attempted, "show")
}

// tolerateLookupFailures keeps a job running when only some certification
// lookups fail, such as a title TMDB has since removed. Those titles keep no
// certification and the rule's unknown-certification setting decides them.
// The job still fails when it is canceled or when every lookup failed, which
// points at the TMDB key or TMDB itself rather than single titles.
func tolerateLookupFailures(ctx context.Context, err error, attempted int, mediaType string) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	failed := 1
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		failed = len(joined.Unwrap())
	}
	if failed >= attempted {
		return err
	}
	slog.Warn("Some certification lookups failed; those titles are treated as having an unknown certification",
		"media_type", mediaType, "failed", failed, "attempted", attempted, "error", err)
	return nil
}
