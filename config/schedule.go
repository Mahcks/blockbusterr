package config

import (
	"fmt"
	"time"

	"github.com/robfig/cron/v3"
)

// MinSyncInterval is the shortest time between runs of a job. Cron
// expressions cannot fire more often than once a minute; durations such as
// "1s" could otherwise run a job back to back, hammering every connected
// service.
const MinSyncInterval = time.Minute

// ParseSyncInterval accepts only schedules that can produce a positive wait
// of at least MinSyncInterval.
func ParseSyncInterval(interval string) (time.Duration, cron.Schedule, error) {
	duration, schedule, err := parseSyncInterval(interval)
	if err == nil && schedule == nil && duration < MinSyncInterval {
		return 0, nil, fmt.Errorf("interval must be at least %s", MinSyncInterval)
	}
	return duration, schedule, err
}

// ParseSavedSyncInterval reads an interval that is already saved. Durations
// shorter than MinSyncInterval, accepted by earlier versions, are raised to
// it so the job keeps running; raised reports that this happened.
func ParseSavedSyncInterval(interval string) (duration time.Duration, schedule cron.Schedule, raised bool, err error) {
	duration, schedule, err = parseSyncInterval(interval)
	if err == nil && schedule == nil && duration < MinSyncInterval {
		return MinSyncInterval, nil, true, nil
	}
	return duration, schedule, false, err
}

func parseSyncInterval(interval string) (time.Duration, cron.Schedule, error) {
	if duration, err := time.ParseDuration(interval); err == nil {
		if duration > 0 {
			return duration, nil, nil
		}
		return 0, nil, fmt.Errorf("interval must be positive")
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	schedule, err := parser.Parse(interval)
	if err != nil || schedule.Next(time.Now()).IsZero() {
		return 0, nil, fmt.Errorf("interval must be a positive duration or five-field cron expression with a future occurrence")
	}
	return 0, schedule, nil
}
