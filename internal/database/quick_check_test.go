package database

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

func TestQuickCheckReportsADamagedFile(t *testing.T) {
	dir := t.TempDir()
	db, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QuickCheck(); err != nil {
		t.Fatalf("new database should pass quick_check: %v", err)
	}
	title := strings.Repeat("x", 500)
	for i := 0; i < 400; i++ {
		if err := db.LogActivity(ActivityLog{Timestamp: time.Now(), JobType: "test", MediaType: "movie", Title: title, Status: string(enums.ActivityStatusSkipped)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "blockbusterr.db")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	garbage := make([]byte, 8192)
	for i := range garbage {
		garbage[i] = 0xA5
	}
	if _, err := f.WriteAt(garbage, info.Size()/2); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	damaged, err := New(dir)
	if err != nil {
		t.Skipf("damage reached a page New needs; nothing left to check: %v", err)
	}
	defer func() { _ = damaged.Close() }()
	if err := damaged.QuickCheck(); err == nil {
		t.Fatal("quick_check passed on a damaged file")
	}
}
