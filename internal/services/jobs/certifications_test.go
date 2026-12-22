package jobs

import (
	"context"
	"errors"
	"testing"
)

func TestTolerateLookupFailures(t *testing.T) {
	gone := errors.New("movie 1 certification enrichment failed: TMDB request failed with status 404")
	if err := tolerateLookupFailures(context.Background(), errors.Join(gone), 20, "movie"); err != nil {
		t.Fatalf("one failed lookup out of 20 should not fail the job: %v", err)
	}
	if err := tolerateLookupFailures(context.Background(), errors.Join(gone, gone, gone), 3, "movie"); err == nil {
		t.Fatal("every lookup failing should fail the job")
	}
	if err := tolerateLookupFailures(context.Background(), nil, 5, "show"); err != nil {
		t.Fatalf("no failures: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tolerateLookupFailures(canceled, errors.Join(gone), 20, "movie"); !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled job should stop: %v", err)
	}
}
