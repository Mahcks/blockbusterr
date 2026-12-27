package config

import (
	"encoding/json"
	"testing"
	"time"
)

func FuzzConfigParse(f *testing.F) {
	for _, seed := range []string{"{}", "jobs:\n  sync_interval: 24h\n  list: []", "jobs:\n  list: null", "radarr:\n  url: localhost:7878", "[]", "null", "jobs: &a [*a]"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			t.Skip()
		}
		cfg, err := Parse(data, "")
		if err != nil {
			return
		}
		// Accepted configuration must survive serialization and reloading.
		encoded, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("accepted config cannot serialize: %v", err)
		}
		reloaded, err := Parse(encoded, "")
		if err != nil {
			t.Fatalf("accepted config cannot reload: %v", err)
		}
		again, err := json.Marshal(reloaded)
		if err != nil || string(encoded) != string(again) {
			t.Fatalf("reload changed configuration: %s -> %s (%v)", encoded, again, err)
		}
	})
}

func FuzzSyncInterval(f *testing.F) {
	for _, seed := range []string{"24h", "1ns", "-1s", "0s", "0 0 29 2 *", "0 0 31 2 *", "* * * * *", "@every 0s", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if len(value) > 1024 {
			t.Skip()
		}
		duration, schedule, err := ParseSyncInterval(value)
		if err != nil {
			return
		}
		if schedule == nil {
			if duration < MinSyncInterval {
				t.Fatalf("accepted duration below the minimum: %q", value)
			}
		} else {
			now := time.Now()
			if next := schedule.Next(now); next.IsZero() || !next.After(now) {
				t.Fatalf("accepted schedule without a future occurrence: %q", value)
			}
		}
	})
}
