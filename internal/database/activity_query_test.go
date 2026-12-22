package database

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

// referenceGroupKey restates activityGroupKey in Go, for checking the
// generated column against an independent implementation.
func referenceGroupKey(log ActivityLog) string {
	var identity string
	switch {
	case log.MediaType == "movie" && log.TMDBID > 0:
		identity = fmt.Sprintf("tmdb:%d", log.TMDBID)
	case log.MediaType == "show" && log.TVDBID > 0:
		identity = fmt.Sprintf("tvdb:%d", log.TVDBID)
	case log.MediaType == "show" && log.TMDBID > 0:
		identity = fmt.Sprintf("tmdb:%d", log.TMDBID)
	default:
		identity = fmt.Sprintf("%s:%d", strings.ToLower(log.Title), log.Year)
	}
	key := log.MediaType + "|" + identity + "|" + log.Status + "|" + log.JobType
	if log.RunID > 0 {
		key += fmt.Sprintf("|run:%d", log.RunID)
	}
	return key
}

type referenceGroup struct {
	rep     ActivityLog
	history []int64
}

// referenceActivityPage groups, sorts and pages entries the slow, obvious way.
func referenceActivityPage(entries []ActivityLog, keep func(ActivityLog) bool, field string, asc bool) []referenceGroup {
	sorted := append([]ActivityLog{}, entries...)
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].Timestamp.Equal(sorted[j].Timestamp) {
			return sorted[i].Timestamp.After(sorted[j].Timestamp)
		}
		return sorted[i].ID > sorted[j].ID
	})
	byKey := map[string]*referenceGroup{}
	groups := []*referenceGroup{}
	for _, entry := range sorted {
		if !keep(entry) {
			continue
		}
		key := referenceGroupKey(entry)
		group, ok := byKey[key]
		if !ok {
			group = &referenceGroup{rep: entry}
			byKey[key] = group
			groups = append(groups, group)
		}
		group.history = append(group.history, entry.ID)
	}
	compare := func(a, b ActivityLog) int {
		switch field {
		case "title":
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		case "score":
			return compareOrdered(a.Score, b.Score)
		case "year":
			return compareOrdered(a.Year, b.Year)
		default:
			if a.Timestamp.Equal(b.Timestamp) {
				return 0
			}
			if a.Timestamp.Before(b.Timestamp) {
				return -1
			}
			return 1
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		c := compare(groups[i].rep, groups[j].rep)
		if c == 0 {
			c = compareOrdered(groups[i].rep.ID, groups[j].rep.ID)
		}
		if asc {
			return c < 0
		}
		return c > 0
	})
	result := make([]referenceGroup, len(groups))
	for i, group := range groups {
		result[i] = *group
	}
	return result
}

func compareOrdered[T int | int64 | float64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func seedActivityForQueries(t *testing.T, db *Database) []ActivityLog {
	t.Helper()
	base := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	statuses := []string{string(enums.ActivityStatusRejected), string(enums.ActivityStatusSkipped), string(enums.ActivityStatusAdded)}
	entries := []ActivityLog{}
	for i := range 180 {
		media := "movie"
		if i%3 == 0 {
			media = "show"
		}
		entry := ActivityLog{
			// Every fifth entry shares the previous entry's timestamp, so ties
			// must be broken by id the same way on every path.
			Timestamp: base.Add(time.Duration(i-i%5/4) * time.Minute),
			RunID:     int64(i/30) * int64(i%4), // Some entries have no run.
			JobID:     fmt.Sprintf("job-%d", i%2),
			JobType:   "trending_" + media + "s",
			MediaType: media,
			Title:     fmt.Sprintf("%s Title %d", []string{"alpha", "Beta", "gamma"}[i%3], i%11),
			Year:      2000 + i%7,
			Score:     float64(i%13) / 2,
			Status:    statuses[i%len(statuses)],
			Language:  []string{"en", "fr"}[i%2],
		}
		switch i % 4 {
		case 0:
			entry.TMDBID = 100 + i%9
		case 1:
			entry.TVDBID = 200 + i%9
			entry.TMDBID = 300 + i%9
		case 2:
			entry.TMDBID = 300 + i%9
		}
		if entry.Status == string(enums.ActivityStatusRejected) {
			entry.FilterDetails = fmt.Sprintf(`[{"name":%q,"passed":false}]`, []string{"Minimum Year", "Blocked genre"}[i%2])
		}
		if err := db.LogActivity(entry); err != nil {
			t.Fatal(err)
		}
		entry.ID = int64(i + 1)
		entries = append(entries, entry)
	}
	return entries
}

func TestDedupedActivityPagesMatchReferenceGrouping(t *testing.T) {
	db, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	entries := seedActivityForQueries(t, db)

	filters := map[string]struct {
		query ActivityQuery
		keep  func(ActivityLog) bool
	}{
		"all":      {ActivityQuery{}, func(ActivityLog) bool { return true }},
		"rejected": {ActivityQuery{Status: string(enums.ActivityStatusRejected)}, func(e ActivityLog) bool { return e.Status == string(enums.ActivityStatusRejected) }},
		"shows":    {ActivityQuery{MediaType: "show"}, func(e ActivityLog) bool { return e.MediaType == "show" }},
		"search":   {ActivityQuery{Search: "beta"}, func(e ActivityLog) bool { return strings.Contains(strings.ToLower(e.Title), "beta") }},
		"reason": {ActivityQuery{Reason: "Blocked genre"}, func(e ActivityLog) bool {
			return e.Status == string(enums.ActivityStatusRejected) && strings.Contains(e.FilterDetails, "Blocked genre")
		}},
		"run": {ActivityQuery{RunID: new(int64(2))}, func(e ActivityLog) bool { return e.RunID == 2 }},
	}
	const pageSize = 7
	for name, filter := range filters {
		for _, field := range []string{"timestamp", "title", "score", "year"} {
			for _, asc := range []bool{false, true} {
				want := referenceActivityPage(entries, filter.keep, field, asc)
				if len(want) == 0 {
					t.Fatalf("%s: reference has no groups; the seed doesn't exercise this filter", name)
				}
				order := "desc"
				if asc {
					order = "asc"
				}
				for offset := 0; offset < len(want); offset += pageSize {
					query := filter.query
					query.Dedupe, query.Sort, query.Order, query.Limit, query.Offset = true, field, order, pageSize, offset
					page, err := db.QueryActivity(query)
					if err != nil {
						t.Fatalf("%s %s %s offset %d: %v", name, field, order, offset, err)
					}
					if page.Total != len(want) {
						t.Fatalf("%s %s %s: Total = %d, want %d", name, field, order, page.Total, len(want))
					}
					wantPage := want[offset:min(offset+pageSize, len(want))]
					if len(page.Groups) != len(wantPage) {
						t.Fatalf("%s %s %s offset %d: %d groups, want %d", name, field, order, offset, len(page.Groups), len(wantPage))
					}
					for i, group := range page.Groups {
						expected := wantPage[i]
						history := make([]int64, len(group.History))
						for h, log := range group.History {
							history[h] = log.ID
						}
						if group.Log.ID != expected.rep.ID || group.Count != len(expected.history) || fmt.Sprint(history) != fmt.Sprint(expected.history) {
							t.Fatalf("%s %s %s offset %d row %d: got rep %d count %d history %v, want rep %d count %d history %v",
								name, field, order, offset, i, group.Log.ID, group.Count, history, expected.rep.ID, len(expected.history), expected.history)
						}
					}
				}
			}
		}
	}
}

func TestRejectionReasonIsStoredAndFollowsStatusChanges(t *testing.T) {
	db, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	now := time.Now()
	for _, entry := range []ActivityLog{
		{Timestamp: now, JobType: "trending_movies", MediaType: "movie", Title: "A", TMDBID: 1, Status: string(enums.ActivityStatusRejected), FilterDetails: `[{"name":"Minimum Year","passed":false}]`},
		{Timestamp: now, JobType: "trending_movies", MediaType: "movie", Title: "B", TMDBID: 2, Status: string(enums.ActivityStatusRejected), Message: "rating too low"},
		{Timestamp: now, JobType: "trending_movies", MediaType: "movie", Title: "C", TMDBID: 3, Status: string(enums.ActivityStatusAdded)},
	} {
		if err := db.LogActivity(entry); err != nil {
			t.Fatal(err)
		}
	}
	total, breakdown, err := db.GetRejectionBreakdown()
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || breakdown["Minimum Year"] != 1 || breakdown["Minimum Rating"] != 1 {
		t.Fatalf("breakdown = %d %v, want 2 with one Minimum Year and one Minimum Rating", total, breakdown)
	}

	// Entry 3 turns rejected (gains a reason); entry 1 stops being rejected.
	if err := db.UpdateActivityLogStatus(3, string(enums.ActivityStatusRejected), "blocked genre"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateActivityLogStatus(1, string(enums.ActivityStatusAdded), "added"); err != nil {
		t.Fatal(err)
	}
	total, breakdown, err = db.GetRejectionBreakdown()
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || breakdown["Blacklisted Genres"] != 1 || breakdown["Minimum Rating"] != 1 || breakdown["Minimum Year"] != 0 {
		t.Fatalf("after status changes breakdown = %d %v", total, breakdown)
	}
	var stale int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM activity_logs WHERE id = 1 AND rejection_reason IS NOT NULL").Scan(&stale); err != nil {
		t.Fatal(err)
	}
	if stale != 0 {
		t.Fatal("entry no longer rejected kept its rejection_reason")
	}
}

// TestActivitySchemaUpgradeFromPreviousRelease opens a database shaped like
// v2.0.x left it: no group_key or rejection_reason, the old status index, and
// rejected entries never classified.
func TestActivitySchemaUpgradeFromPreviousRelease(t *testing.T) {
	dir := t.TempDir()
	db, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"DROP INDEX idx_activity_group_key",
		"DROP INDEX idx_activity_status_reason_group",
		"ALTER TABLE activity_logs DROP COLUMN group_key",
		"ALTER TABLE activity_logs DROP COLUMN rejection_reason",
		"CREATE INDEX idx_activity_status ON activity_logs(status)",
		"DELETE FROM schema_metadata WHERE key = 'rejection_reason_version'",
	} {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	// More than one backfill batch, written the way v2.0.x wrote them.
	tx, err := db.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range rejectionReasonBackfillBatch + 3 {
		if _, err := tx.Exec(`INSERT INTO activity_logs (timestamp, job_type, media_type, title, year, tmdb_id, status, filter_details) VALUES (?, 'trending_movies', 'movie', ?, 2020, ?, ?, ?)`,
			time.Now(), fmt.Sprintf("Old %d", i), i+1, enums.ActivityStatusRejected, `[{"name":"Runtime","passed":false}]`); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for open := range 2 { // The second open must find everything in place.
		db, err = New(dir)
		if err != nil {
			t.Fatalf("open %d: %v", open+1, err)
		}
		total, breakdown, err := db.GetRejectionBreakdown()
		if err != nil {
			t.Fatal(err)
		}
		if total != rejectionReasonBackfillBatch+3 || breakdown["Runtime"] != total {
			t.Fatalf("open %d: breakdown = %d %v, want every entry classified as Runtime", open+1, total, breakdown)
		}
		page, err := db.QueryActivity(ActivityQuery{Dedupe: true, Reason: "Runtime", Limit: 10})
		if err != nil || page.Total != total || len(page.Groups) != 10 {
			t.Fatalf("open %d: reason page = %d groups of %d, err %v", open+1, len(page.Groups), page.Total, err)
		}
		var oldIndex int
		if err := db.db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name = 'idx_activity_status'").Scan(&oldIndex); err != nil {
			t.Fatal(err)
		}
		if oldIndex != 0 {
			t.Fatal("superseded idx_activity_status was not dropped")
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChangedRejectionClassificationReclassifiesStoredReasons(t *testing.T) {
	dir := t.TempDir()
	db, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.LogActivity(ActivityLog{Timestamp: time.Now(), JobType: "trending_movies", MediaType: "movie", Title: "A", TMDBID: 1,
		Status: string(enums.ActivityStatusRejected), FilterDetails: `[{"name":"Minimum Year","passed":false}]`}); err != nil {
		t.Fatal(err)
	}
	// As if an earlier classification stored something else.
	if _, err := db.db.Exec("UPDATE activity_logs SET rejection_reason = 'Outdated'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("UPDATE schema_metadata SET value = '0' WHERE key = 'rejection_reason_version'"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, breakdown, err := db.GetRejectionBreakdown()
	if err != nil {
		t.Fatal(err)
	}
	if breakdown["Minimum Year"] != 1 || breakdown["Outdated"] != 0 {
		t.Fatalf("breakdown = %v, want the entry reclassified as Minimum Year", breakdown)
	}
}
