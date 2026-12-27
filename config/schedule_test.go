package config

import "testing"

func TestParseSyncInterval(t *testing.T) {
	for _, interval := range []string{"1h", "1m", "0 8 * * *", "* * * * *", "0 0 29 2 *"} {
		if _, _, err := ParseSyncInterval(interval); err != nil {
			t.Errorf("%q: %v", interval, err)
		}
	}
	for _, interval := range []string{"", "0s", "-1s", "1ns", "1s", "59s", "nonsense", "0 0 31 2 *", "@every 0s"} {
		if _, _, err := ParseSyncInterval(interval); err == nil {
			t.Errorf("accepted invalid interval %q", interval)
		}
	}
}

func TestSavedSubMinuteIntervalsAreRaisedNotDropped(t *testing.T) {
	for _, interval := range []string{"1ns", "30s"} {
		duration, schedule, raised, err := ParseSavedSyncInterval(interval)
		if err != nil || schedule != nil || !raised || duration != MinSyncInterval {
			t.Errorf("%q: duration=%s raised=%t err=%v, want %s raised", interval, duration, raised, err, MinSyncInterval)
		}
	}
	if _, _, raised, err := ParseSavedSyncInterval("2h"); err != nil || raised {
		t.Errorf("2h: raised=%t err=%v", raised, err)
	}
	for _, interval := range []string{"0s", "-1s", "nonsense"} {
		if _, _, _, err := ParseSavedSyncInterval(interval); err == nil {
			t.Errorf("accepted invalid saved interval %q", interval)
		}
	}
}
