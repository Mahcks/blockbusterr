package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/mahcks/blockbusterr/internal/database"
	"github.com/mahcks/blockbusterr/pkg/enums"
)

// Go runs fn in its own goroutine. A panic is logged instead of stopping the
// application, so one faulty job cannot take down the server or other jobs.
func Go(name string, fn func()) {
	go func() {
		defer LogPanic(name)
		fn()
	}()
}

// LogPanic recovers and logs a panic. Call it directly with defer.
func LogPanic(name string) {
	if r := recover(); r != nil {
		slog.Error("job panicked", "job", name, "panic", r, "stack", string(debug.Stack()))
	}
}

// runRecovered calls run and reports a panic as an error.
func runRecovered(ctx context.Context, id string, run func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("job panicked", "job_id", id, "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("job %s stopped after an internal error: %v", id, r)
		}
	}()
	return run(ctx)
}

// failRunOnPanic closes an open Job Run as failed when its execution panics,
// then lets the panic continue to the caller's recovery. Call it directly with defer.
func failRunOnPanic(db *database.Database, runID int64) {
	r := recover()
	if r == nil {
		return
	}
	if db != nil && runID > 0 {
		_ = db.CompleteJobRun(runID, time.Now(), string(enums.JobRunStatusFailed), 0, 0, 0, 0, 0, 0, 1, fmt.Sprintf("Stopped after an internal error: %v", r))
	}
	panic(r)
}

// failCycleOnPanic closes an open selection cycle as failed when it panics,
// then lets the panic continue to the caller's recovery. Call it directly with defer.
func failCycleOnPanic(db *database.Database, cycleID int64) {
	r := recover()
	if r == nil {
		return
	}
	if db != nil && cycleID > 0 {
		_ = db.AbandonSelectionCycle(cycleID, fmt.Sprintf("Stopped after an internal error: %v", r))
	}
	panic(r)
}
