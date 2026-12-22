package jobs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/internal/integrations"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

func TestExecutionCoordinatorRecoversPanics(t *testing.T) {
	coordinator := NewExecutionCoordinator(context.Background())
	defer coordinator.Stop()

	err := coordinator.Run(context.Background(), "panicking-job", func(context.Context) error {
		panic("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Run error = %v, want the panic reported as an error", err)
	}

	// The job slot must be released so the job can run again.
	if err := coordinator.Run(context.Background(), "panicking-job", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("second Run error = %v", err)
	}

	done := make(chan struct{})
	if err := coordinator.Start(context.Background(), "panicking-start", func(context.Context) error {
		defer close(done)
		panic("boom")
	}); err != nil {
		t.Fatal(err)
	}
	<-done
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := coordinator.Run(context.Background(), "panicking-start", func(context.Context) error { return nil })
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job slot not released after panic: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGoRecoversPanics(t *testing.T) {
	done := make(chan struct{})
	Go("panicking-trigger", func() {
		defer close(done)
		panic("boom")
	})
	<-done
}

func TestPanickingJobRunIsMarkedFailed(t *testing.T) {
	db, err := database.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	executor := &MovieJobExecutor{Config: &config.Config{}, Database: db, DryRun: true, discovery: &DiscoveryClient{}}
	err = runRecovered(context.Background(), "panicking-run", func(ctx context.Context) error {
		return executor.Execute(ctx, JobConfig{JobID: "panicking-run", JobName: "Panicking run", MediaType: "movie", Mode: "direct", Limit: 1},
			func(context.Context, *DiscoveryClient, int, string) ([]integrations.Movie, error) {
				panic("boom")
			})
	})
	if err == nil {
		t.Fatal("expected the panic to be reported as an error")
	}

	runs, err := db.GetRecentJobRuns(1, "panicking-run")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != string(enums.JobRunStatusFailed) || !strings.Contains(runs[0].ErrorMessage, "boom") {
		t.Fatalf("job run = %+v, want one failed run mentioning the panic", runs)
	}
}

func TestPanickingSelectionCycleIsMarkedFailed(t *testing.T) {
	db, err := database.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	_ = runRecovered(context.Background(), "panicking-cycle", func(context.Context) error {
		cycleID, err := db.StartSelectionCycle(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		defer failCycleOnPanic(db, cycleID)
		panic("boom")
	})

	cycles, err := db.GetRecentSelectionCycles(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cycles) != 1 || cycles[0].Status != enums.SelectionCycleFailed || !strings.Contains(cycles[0].ErrorMessage, "boom") {
		t.Fatalf("selection cycle = %+v, want one failed cycle mentioning the panic", cycles)
	}
}
