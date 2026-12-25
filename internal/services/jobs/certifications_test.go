package jobs

import (
	"context"
	"errors"
	"testing"

	"github.com/mahcks/blockbusterr/internal/integrations"
)

func TestTolerateLookups(t *testing.T) {
	gone := errors.New("movie 1 certification enrichment failed: TMDB request failed with status 404")
	partial := &integrations.PartialLookupError{Failed: 1, Attempted: 20, Err: gone}
	if err := tolerateLookups(partial, "movie"); err != nil {
		t.Fatalf("one failed lookup out of 20 should not fail the job: %v", err)
	}
	// A TMDB list joins the movie and show lookups.
	if err := tolerateLookups(errors.Join(partial, partial), "movie"); err != nil {
		t.Fatalf("partial failures on both sides of a list should not fail the job: %v", err)
	}
	for name, err := range map[string]error{
		"every lookup failed": errors.Join(gone, gone, gone),
		"canceled":            context.Canceled,
		"mixed":               errors.Join(partial, gone),
	} {
		if tolerateLookups(err, "movie") == nil {
			t.Errorf("%s: should fail the job", name)
		}
	}
	if err := tolerateLookups(nil, "show"); err != nil {
		t.Fatalf("no failures: %v", err)
	}
}
