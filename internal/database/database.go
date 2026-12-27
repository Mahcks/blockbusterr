package database

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
	"github.com/mattn/go-sqlite3"
)

type Database struct {
	db   *sql.DB
	path string
}

type ActivityLog struct {
	ID            int64     `json:"id"`
	Timestamp     time.Time `json:"timestamp"`
	RunID         int64     `json:"run_id,omitempty"`
	JobID         string    `json:"job_id,omitempty"`
	JobType       string    `json:"job_type"`
	Source        string    `json:"source,omitempty"`
	MediaType     string    `json:"media_type"` // "movie" or "show"
	Title         string    `json:"title"`
	Language      string    `json:"language,omitempty"`
	Year          int       `json:"year"`
	TMDBID        int       `json:"tmdb_id,omitempty"`
	TVDBID        int       `json:"tvdb_id,omitempty"`
	IMDBID        string    `json:"imdb_id,omitempty"`
	PosterURL     string    `json:"poster_url,omitempty"`
	Score         float64   `json:"score,omitempty"` // Content score (0-1)
	Rank          int       `json:"rank,omitempty"`  // Rank among all items
	Status        string    `json:"status"`          // "added", "failed", "skipped"
	Message       string    `json:"message,omitempty"`
	FilterDetails string    `json:"filter_details,omitempty"` // JSON array of filter checks
}

type JobRun struct {
	ID           int64      `json:"id"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	DurationMs   int64      `json:"duration_ms"`
	JobID        string     `json:"job_id,omitempty"`
	JobName      string     `json:"job_name"`
	MediaType    string     `json:"media_type"` // "movie" or "show"
	Mode         string     `json:"mode"`       // "direct" or "jellyseerr"
	Status       string     `json:"status"`     // "running", "completed", "failed"
	TotalFound   int        `json:"total_found"`
	PassedFilter int        `json:"passed_filters"`
	Added        int        `json:"added"`
	Requested    int        `json:"requested"`
	Skipped      int        `json:"skipped"`
	Rejected     int        `json:"rejected"`
	Failed       int        `json:"failed"`
	ErrorMessage string     `json:"error_message,omitempty"`
}

type ActivityDailyCount struct {
	Day          string `json:"day"` // YYYY-MM-DD
	Added        int    `json:"added"`
	Requested    int    `json:"requested"`
	WouldAdd     int    `json:"would_add"`
	WouldRequest int    `json:"would_request"`
	Rejected     int    `json:"rejected"`
	Skipped      int    `json:"skipped"`
	Failed       int    `json:"failed"`
}

type DeliveryBudgetUsage struct {
	Movies int
	Shows  int
}

type DeliveryIdentity struct {
	MediaType string
	TMDBID    int
	TVDBID    int
	IMDBID    string
}

func (identity DeliveryIdentity) Key() string {
	switch identity.MediaType {
	case string(enums.MediaTypeMovie):
		if identity.TMDBID > 0 {
			return fmt.Sprintf("movie:tmdb:%d", identity.TMDBID)
		}
		if identity.IMDBID != "" {
			return "movie:imdb:" + identity.IMDBID
		}
	case string(enums.MediaTypeShow):
		if identity.TMDBID > 0 {
			return fmt.Sprintf("show:tmdb:%d", identity.TMDBID)
		}
		if identity.TVDBID > 0 {
			return fmt.Sprintf("show:tvdb:%d", identity.TVDBID)
		}
		if identity.IMDBID != "" {
			return "show:imdb:" + identity.IMDBID
		}
	}
	return ""
}

func New(dataDir string) (*Database, error) {
	// Ensure data directory exists
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		if isDatabaseWritePermissionError(err) {
			return nil, databaseWritePermissionError(dataDir, err)
		}
		return nil, fmt.Errorf("failed to create data directory: %w", err)
	}

	dbPath := filepath.Join(dataDir, "blockbusterr.db")
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		if isDatabaseWritePermissionError(err) {
			return nil, databaseWritePermissionError(dataDir, err)
		}
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Set connection pool settings
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	database := &Database{db: db, path: dbPath}

	// Initialize schema
	err = database.initSchema()
	if err == nil {
		err = database.recoverInterruptedRuns()
	}
	if err != nil {
		schemaErr := err
		if closeErr := db.Close(); closeErr != nil {
			return nil, fmt.Errorf("failed to initialize schema (%v) and close db: %w", schemaErr, closeErr)
		}
		if isDatabaseWritePermissionError(schemaErr) {
			return nil, databaseWritePermissionError(dataDir, schemaErr)
		}
		return nil, fmt.Errorf("failed to initialize schema: %w", schemaErr)
	}

	return database, nil
}

// QuickCheck runs SQLite's quick_check and returns an error describing the
// first problem it finds, or nil when the file is intact.
func (d *Database) QuickCheck() error {
	var result string
	if err := d.db.QueryRow(`PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	return nil
}

// No execution survives reopening this single-process database. Preserve
// delivery history and uncertain cycle accounting; never retry automatically.
func (d *Database) recoverInterruptedRuns() error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now()
	message := "Interrupted before completion; application restarted"
	if _, err := tx.Exec(`UPDATE job_runs SET status = ?, finished_at = ?, error_message = ? WHERE status = ?`, enums.JobRunStatusFailed, now, message, enums.JobRunStatusRunning); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE selection_cycles SET status = ?, finished_at = ?, error_message = ?, accounting_complete = 0 WHERE status = ?`, enums.SelectionCycleFailed, now, message, enums.SelectionCycleRunning); err != nil {
		return err
	}
	return tx.Commit()
}

func isDatabaseWritePermissionError(err error) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	var sqliteErr sqlite3.Error
	return errors.As(err, &sqliteErr) && (sqliteErr.Code == sqlite3.ErrPerm || sqliteErr.Code == sqlite3.ErrReadonly || sqliteErr.Code == sqlite3.ErrCantOpen)
}

func databaseWritePermissionError(dataDir string, err error) error {
	return fmt.Errorf("database storage at %q is not writable by Blockbusterr (UID/GID 10001:10001); on the Docker host, stop Blockbusterr, run `sudo chown -R 10001:10001 <mounted-data-directory>`, then start Blockbusterr again: %w", dataDir, err)
}

func (d *Database) initSchema() error {
	schema := `
		CREATE TABLE IF NOT EXISTS activity_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp DATETIME DEFAULT CURRENT_TIMESTAMP,
			run_id INTEGER,
			job_id TEXT,
		job_type TEXT NOT NULL,
		media_type TEXT NOT NULL,
		title TEXT NOT NULL,
		year INTEGER,
		tmdb_id INTEGER,
		tvdb_id INTEGER,
		imdb_id TEXT,
		poster_url TEXT,
		language TEXT,
		score REAL,
		rank INTEGER,
		status TEXT NOT NULL,
		message TEXT,
		filter_details TEXT
		);

		CREATE INDEX IF NOT EXISTS idx_activity_timestamp ON activity_logs(timestamp DESC);
		CREATE INDEX IF NOT EXISTS idx_activity_job_type ON activity_logs(job_type);

	CREATE TABLE IF NOT EXISTS delivery_memory (
		media_key TEXT PRIMARY KEY,
		media_type TEXT NOT NULL,
		tmdb_id INTEGER,
		tvdb_id INTEGER,
		imdb_id TEXT,
		delivered_at DATETIME NOT NULL,
		outcome TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS schema_metadata (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS job_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		started_at DATETIME NOT NULL,
		finished_at DATETIME,
		duration_ms INTEGER NOT NULL DEFAULT 0,
		job_id TEXT,
		job_name TEXT NOT NULL,
		media_type TEXT NOT NULL,
		mode TEXT,
		status TEXT NOT NULL DEFAULT 'running',
		total_found INTEGER NOT NULL DEFAULT 0,
		passed_filters INTEGER NOT NULL DEFAULT 0,
		added INTEGER NOT NULL DEFAULT 0,
		requested INTEGER NOT NULL DEFAULT 0,
		skipped INTEGER NOT NULL DEFAULT 0,
		rejected INTEGER NOT NULL DEFAULT 0,
		failed INTEGER NOT NULL DEFAULT 0,
		error_message TEXT
	);

	CREATE INDEX IF NOT EXISTS idx_job_runs_started_at ON job_runs(started_at DESC);
	CREATE INDEX IF NOT EXISTS idx_job_runs_job_id ON job_runs(job_id);
	CREATE INDEX IF NOT EXISTS idx_job_runs_status ON job_runs(status);

	CREATE TABLE IF NOT EXISTS delivery_budget_reservations (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		reserved_at DATETIME NOT NULL,
		run_id INTEGER NOT NULL,
		job_id TEXT NOT NULL,
		media_type TEXT NOT NULL
	);

	CREATE INDEX IF NOT EXISTS idx_delivery_budget_media_time ON delivery_budget_reservations(media_type, reserved_at);
	CREATE INDEX IF NOT EXISTS idx_delivery_budget_run ON delivery_budget_reservations(run_id);

	CREATE TABLE IF NOT EXISTS selection_cycles (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		started_at DATETIME NOT NULL,
		finished_at DATETIME,
		status TEXT NOT NULL,
		movie_winners INTEGER NOT NULL DEFAULT 0,
		show_winners INTEGER NOT NULL DEFAULT 0,
		movie_delivered INTEGER NOT NULL DEFAULT 0,
		show_delivered INTEGER NOT NULL DEFAULT 0,
		failed_items INTEGER NOT NULL DEFAULT 0,
		accounting_complete INTEGER NOT NULL DEFAULT 0,
		error_message TEXT
	);

	CREATE TABLE IF NOT EXISTS selection_cycle_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		cycle_id INTEGER NOT NULL,
		media_key TEXT NOT NULL,
		job_id TEXT NOT NULL,
		job_ids TEXT NOT NULL,
		sources TEXT NOT NULL,
		score REAL NOT NULL,
		rank INTEGER NOT NULL,
		reason TEXT NOT NULL,
		snapshot TEXT NOT NULL DEFAULT '{}',
		FOREIGN KEY(cycle_id) REFERENCES selection_cycles(id)
	);

	CREATE INDEX IF NOT EXISTS idx_selection_cycle_items_cycle ON selection_cycle_items(cycle_id);

	`

	_, err := d.db.Exec(schema)
	if err != nil {
		return err
	}
	if _, err = d.db.Exec("DELETE FROM delivery_budget_reservations WHERE reserved_at < datetime('now', '-31 days')"); err != nil {
		return err
	}

	// Repair every optional Activity column independently. Older releases could
	// leave partially migrated schemas when one paired column already existed.
	for _, definition := range []string{
		"run_id INTEGER", "job_id TEXT", "imdb_id TEXT", "poster_url TEXT",
		"language TEXT", "score REAL", "rank INTEGER", "filter_details TEXT",
	} {
		if err := d.ensureActivityLogsColumn(definition); err != nil {
			return err
		}
	}

	// Ensure job_id index exists for filtering/grouping performance
	_, err = d.db.Exec("CREATE INDEX IF NOT EXISTS idx_activity_job_id ON activity_logs(job_id)")
	if err != nil {
		return err
	}
	_, err = d.db.Exec("CREATE INDEX IF NOT EXISTS idx_activity_run_id ON activity_logs(run_id)")
	if err != nil {
		return err
	}
	if err := d.ensureActivityQueryColumns(); err != nil {
		return err
	}

	for _, definition := range []string{"movie_delivered INTEGER NOT NULL DEFAULT 0", "show_delivered INTEGER NOT NULL DEFAULT 0", "failed_items INTEGER NOT NULL DEFAULT 0", "accounting_complete INTEGER NOT NULL DEFAULT 0"} {
		if err := d.ensureTableColumn("selection_cycles", definition); err != nil {
			return err
		}
	}
	if err := d.ensureTableColumn("selection_cycle_items", "snapshot TEXT NOT NULL DEFAULT '{}'"); err != nil {
		return err
	}

	return d.backfillDeliveryMemory()
}

// ensureActivityQueryColumns adds the indexed columns the Activity page groups
// and filters on, so it doesn't recompute them for every entry on each load.
func (d *Database) ensureActivityQueryColumns() error {
	// VIRTUAL generated columns can be added to an existing table and always
	// track the row, including later status changes. Older releases ignore it.
	if err := d.ensureActivityLogsColumn("group_key TEXT GENERATED ALWAYS AS (" + activityGroupKey + ") VIRTUAL"); err != nil {
		return err
	}
	if err := d.ensureActivityLogsColumn("rejection_reason TEXT"); err != nil {
		return err
	}
	if _, err := d.db.Exec("CREATE INDEX IF NOT EXISTS idx_activity_group_key ON activity_logs(group_key, timestamp DESC, id DESC)"); err != nil {
		return err
	}
	// Backfill before indexing rejection_reason, so the first upgrade doesn't
	// update that index once per entry.
	if err := d.backfillRejectionReasons(); err != nil {
		return err
	}
	// Also covers counting distinct groups for status and reason filters.
	if _, err := d.db.Exec("CREATE INDEX IF NOT EXISTS idx_activity_status_reason_group ON activity_logs(status, rejection_reason, group_key)"); err != nil {
		return err
	}
	// Superseded by idx_activity_status_reason_group, which starts with status.
	// Left in place, the planner prefers it and then reads every matching row
	// to compute group_key. An older release recreates it on downgrade.
	_, err := d.db.Exec("DROP INDEX IF EXISTS idx_activity_status")
	return err
}

// rejectionReasonVersion identifies the rejectionReason classification stored
// in rejection_reason. Bump it when that classification changes.
const rejectionReasonVersion = "1"

const rejectionReasonBackfillBatch = 5000

// backfillRejectionReasons classifies rejected entries that have no stored
// reason: entries from before the column existed, or written by an older
// release after a downgrade. When the classification changed, it reclassifies
// all of them.
func (d *Database) backfillRejectionReasons() error {
	var stored string
	err := d.db.QueryRow("SELECT value FROM schema_metadata WHERE key = 'rejection_reason_version'").Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if stored != rejectionReasonVersion {
		if _, err := d.db.Exec("UPDATE activity_logs SET rejection_reason = NULL WHERE rejection_reason IS NOT NULL"); err != nil {
			return err
		}
	}

	type pending struct {
		id                     int64
		filterDetails, message string
	}
	// Walk by id so each batch resumes where the last ended, whichever index
	// exists yet.
	var afterID int64
	for {
		rows, err := d.db.Query(`SELECT id, COALESCE(filter_details, ''), COALESCE(message, '') FROM activity_logs
			WHERE id > ? AND status = ? AND rejection_reason IS NULL ORDER BY id LIMIT ?`, afterID, enums.ActivityStatusRejected, rejectionReasonBackfillBatch)
		if err != nil {
			return err
		}
		batch := []pending{}
		for rows.Next() {
			var entry pending
			if err := rows.Scan(&entry.id, &entry.filterDetails, &entry.message); err != nil {
				_ = rows.Close()
				return err
			}
			batch = append(batch, entry)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		afterID = batch[len(batch)-1].id

		tx, err := d.db.Begin()
		if err != nil {
			return err
		}
		update, err := tx.Prepare("UPDATE activity_logs SET rejection_reason = ? WHERE id = ?")
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		for _, entry := range batch {
			if _, err := update.Exec(rejectionReason(entry.filterDetails, entry.message), entry.id); err != nil {
				_ = update.Close()
				_ = tx.Rollback()
				return err
			}
		}
		if err := update.Close(); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	_, err = d.db.Exec(`INSERT INTO schema_metadata (key, value) VALUES ('rejection_reason_version', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, rejectionReasonVersion)
	return err
}

func (d *Database) ensureActivityLogsColumn(definition string) error {
	return d.ensureTableColumn("activity_logs", definition)
}

func (d *Database) ensureTableColumn(table, definition string) error {
	column := strings.Fields(definition)[0]
	var exists int
	// table_xinfo, unlike table_info, also lists generated columns.
	if err := d.db.QueryRow("SELECT COUNT(*) FROM pragma_table_xinfo(?) WHERE name = ?", table, column).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	_, err := d.db.Exec("ALTER TABLE " + table + " ADD COLUMN " + definition)
	return err
}

// TryReserveDelivery atomically claims one delivery slot. Zero means unlimited.
// The caller releases the reservation when the downstream delivery does not succeed.
func (d *Database) TryReserveDelivery(runID int64, jobID, mediaType string, perRunLimit, globalLimit int, since time.Time) (int64, string, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = tx.Rollback() }()

	if perRunLimit > 0 {
		var count int
		if err := tx.QueryRow("SELECT COUNT(*) FROM delivery_budget_reservations WHERE run_id = ?", runID).Scan(&count); err != nil {
			return 0, "", err
		}
		if count >= perRunLimit {
			return 0, "Job delivery limit reached", nil
		}
	}

	if globalLimit > 0 {
		var count int
		if err := tx.QueryRow("SELECT COUNT(*) FROM delivery_budget_reservations WHERE media_type = ? AND reserved_at >= ?", mediaType, since).Scan(&count); err != nil {
			return 0, "", err
		}
		if count >= globalLimit {
			return 0, "Global delivery limit reached", nil
		}
	}

	result, err := tx.Exec(
		"INSERT INTO delivery_budget_reservations (reserved_at, run_id, job_id, media_type) VALUES (?, ?, ?, ?)",
		time.Now(), runID, jobID, mediaType,
	)
	if err != nil {
		return 0, "", err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return id, "", nil
}

func (d *Database) ReleaseDeliveryReservation(id int64) error {
	if id == 0 {
		return nil
	}
	_, err := d.db.Exec("DELETE FROM delivery_budget_reservations WHERE id = ?", id)
	return err
}

func (d *Database) CountDeliveriesSince(mediaType string, since time.Time) (int, error) {
	var count int
	err := d.db.QueryRow(
		"SELECT COUNT(*) FROM delivery_budget_reservations WHERE media_type = ? AND reserved_at >= ?",
		mediaType, since,
	).Scan(&count)
	return count, err
}

func (d *Database) GetDeliveryBudgetUsage(period string) (DeliveryBudgetUsage, error) {
	window := 24 * time.Hour
	switch period {
	case "weekly":
		window = 7 * 24 * time.Hour
	case "monthly":
		window = 30 * 24 * time.Hour
	}
	since := time.Now().Add(-window)
	movies, err := d.CountDeliveriesSince("movie", since)
	if err != nil {
		return DeliveryBudgetUsage{}, err
	}
	shows, err := d.CountDeliveriesSince("show", since)
	return DeliveryBudgetUsage{Movies: movies, Shows: shows}, err
}

func (d *Database) Close() error {
	return d.db.Close()
}

func (d *Database) GetActivityDebug() (map[string]any, error) {
	result := map[string]any{
		"db_path": d.path,
	}

	var activityCount int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM activity_logs").Scan(&activityCount); err != nil {
		return nil, err
	}
	result["activity_count"] = activityCount

	var hasJobRuns int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='job_runs'").Scan(&hasJobRuns); err != nil {
		return nil, err
	}
	result["has_job_runs"] = hasJobRuns > 0

	if hasJobRuns > 0 {
		var jobRunsCount int
		if err := d.db.QueryRow("SELECT COUNT(*) FROM job_runs").Scan(&jobRunsCount); err != nil {
			return nil, err
		}
		result["job_runs_count"] = jobRunsCount
	}

	var hasRunID int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('activity_logs') WHERE name='run_id'").Scan(&hasRunID); err != nil {
		return nil, err
	}
	result["has_run_id_column"] = hasRunID > 0

	var hasJobID int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('activity_logs') WHERE name='job_id'").Scan(&hasJobID); err != nil {
		return nil, err
	}
	result["has_job_id_column"] = hasJobID > 0

	return result, nil
}

// LogActivity adds a new activity log entry
func (d *Database) LogActivity(log ActivityLog) error {
	query := `
		INSERT INTO activity_logs (timestamp, run_id, job_id, job_type, media_type, title, language, year, tmdb_id, tvdb_id, imdb_id, poster_url, score, rank, status, message, filter_details, rejection_reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(query, log.Timestamp, log.RunID, log.JobID, log.JobType, log.MediaType, log.Title, log.Language, log.Year,
		log.TMDBID, log.TVDBID, log.IMDBID, log.PosterURL, log.Score, log.Rank, log.Status, log.Message, log.FilterDetails,
		storedRejectionReason(log.Status, log.FilterDetails, log.Message)); err != nil {
		return err
	}
	if isSuccessfulDelivery(log.Status, log.Message) {
		if err := upsertDeliveryMemory(tx, log); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LatestSuccessfulDelivery returns the most recent time Blockbusterr delivered a title.
func (d *Database) LatestSuccessfulDelivery(mediaType string, tmdbID, tvdbID int) (time.Time, bool, error) {
	identity := DeliveryIdentity{MediaType: mediaType, TMDBID: tmdbID, TVDBID: tvdbID}
	deliveries, err := d.LatestSuccessfulDeliveries([]DeliveryIdentity{identity})
	deliveredAt, found := deliveries[identity.Key()]
	return deliveredAt, found, err
}

func isSuccessfulDelivery(status, message string) bool {
	return (status == string(enums.ActivityStatusAdded) || status == string(enums.ActivityStatusRequested)) &&
		!strings.HasPrefix(message, "[DRY RUN]")
}

type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func upsertDeliveryMemory(exec sqlExecutor, log ActivityLog) error {
	identity := DeliveryIdentity{MediaType: log.MediaType, TMDBID: log.TMDBID, TVDBID: log.TVDBID, IMDBID: log.IMDBID}
	key := identity.Key()
	if key == "" {
		return nil
	}
	_, err := exec.Exec(`
		INSERT INTO delivery_memory (media_key, media_type, tmdb_id, tvdb_id, imdb_id, delivered_at, outcome)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(media_key) DO UPDATE SET
			tmdb_id = excluded.tmdb_id, tvdb_id = excluded.tvdb_id, imdb_id = excluded.imdb_id,
			delivered_at = excluded.delivered_at, outcome = excluded.outcome
		WHERE excluded.delivered_at >= delivery_memory.delivered_at`,
		key, log.MediaType, log.TMDBID, log.TVDBID, log.IMDBID, log.Timestamp, log.Status,
	)
	return err
}

func (d *Database) backfillDeliveryMemory() error {
	var complete int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM schema_metadata WHERE key = 'delivery_memory_backfill_v1'").Scan(&complete); err != nil {
		return err
	}
	if complete > 0 {
		return nil
	}
	rows, err := d.db.Query(`
		SELECT timestamp, media_type, tmdb_id, tvdb_id, imdb_id, status, COALESCE(message, '')
		FROM activity_logs
		WHERE status IN (?, ?)
		ORDER BY timestamp`, enums.ActivityStatusAdded, enums.ActivityStatusRequested)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	logs := make([]ActivityLog, 0)
	for rows.Next() {
		var log ActivityLog
		var tmdbID, tvdbID sql.NullInt64
		var imdbID sql.NullString
		if err := rows.Scan(&log.Timestamp, &log.MediaType, &tmdbID, &tvdbID, &imdbID, &log.Status, &log.Message); err != nil {
			return err
		}
		if tmdbID.Valid {
			log.TMDBID = int(tmdbID.Int64)
		}
		if tvdbID.Valid {
			log.TVDBID = int(tvdbID.Int64)
		}
		if imdbID.Valid {
			log.IMDBID = imdbID.String
		}
		if isSuccessfulDelivery(log.Status, log.Message) {
			logs = append(logs, log)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, log := range logs {
		if err := upsertDeliveryMemory(tx, log); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("INSERT INTO schema_metadata (key, value) VALUES ('delivery_memory_backfill_v1', 'complete')"); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *Database) LatestSuccessfulDeliveries(identities []DeliveryIdentity) (map[string]time.Time, error) {
	result := make(map[string]time.Time, len(identities))
	keys := make([]string, 0, len(identities))
	seen := make(map[string]struct{}, len(identities))
	legacyKeys := make(map[string]string)
	for _, identity := range identities {
		key := identity.Key()
		if key == "" {
			continue
		}
		lookupKeys := []string{key}
		if identity.MediaType == string(enums.MediaTypeShow) && identity.TMDBID > 0 && identity.TVDBID > 0 {
			legacyKey := (DeliveryIdentity{MediaType: identity.MediaType, TVDBID: identity.TVDBID}).Key()
			legacyKeys[key] = legacyKey
			lookupKeys = append(lookupKeys, legacyKey)
		}
		for _, lookupKey := range lookupKeys {
			if _, ok := seen[lookupKey]; !ok {
				seen[lookupKey] = struct{}{}
				keys = append(keys, lookupKey)
			}
		}
	}
	if len(keys) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	args := make([]any, len(keys))
	for index := range keys {
		args[index] = keys[index]
	}
	rows, err := d.db.Query("SELECT media_key, delivered_at FROM delivery_memory WHERE media_key IN ("+placeholders+")", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		var deliveredAt time.Time
		if err := rows.Scan(&key, &deliveredAt); err != nil {
			return nil, err
		}
		result[key] = deliveredAt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Older show deliveries recorded only TVDB IDs. Reuse that known identity
	// without guessing a TMDB mapping or ignoring a more recent delivery.
	for key, legacyKey := range legacyKeys {
		if deliveredAt, found := result[legacyKey]; found && deliveredAt.After(result[key]) {
			result[key] = deliveredAt
		}
	}
	return result, nil
}

// GetRecentActivityFiltered retrieves recent activity logs with optional filters
func (d *Database) GetRecentActivityFiltered(limit int, status, mediaType, job, language string) ([]ActivityLog, error) {
	query := `
		SELECT id, timestamp, run_id, job_id, job_type, media_type, title, language, year, tmdb_id, tvdb_id, imdb_id, poster_url, score, rank, status, message, filter_details
		FROM activity_logs
		WHERE 1=1
	`
	args := []any{}

	if status != "" {
		query += " AND status = ?"
		args = append(args, status)
	}
	if mediaType != "" {
		query += " AND media_type = ?"
		args = append(args, mediaType)
	}
	if job != "" {
		query += " AND (job_id = ? OR job_type = ?)"
		args = append(args, job, job)
	}
	if language != "" {
		query += " AND language = ?"
		args = append(args, language)
	}

	query += " ORDER BY timestamp DESC LIMIT ?"
	args = append(args, limit)

	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var logs []ActivityLog
	for rows.Next() {
		var log ActivityLog
		var runID, tmdbID, tvdbID, rank sql.NullInt64
		var message, imdbID, jobID, posterURL, filterDetails, languageValue sql.NullString
		var score sql.NullFloat64

		err := rows.Scan(
			&log.ID,
			&log.Timestamp,
			&runID,
			&jobID,
			&log.JobType,
			&log.MediaType,
			&log.Title,
			&languageValue,
			&log.Year,
			&tmdbID,
			&tvdbID,
			&imdbID,
			&posterURL,
			&score,
			&rank,
			&log.Status,
			&message,
			&filterDetails,
		)
		if err != nil {
			return nil, err
		}

		if tmdbID.Valid {
			log.TMDBID = int(tmdbID.Int64)
		}
		if runID.Valid {
			log.RunID = runID.Int64
		}
		if tvdbID.Valid {
			log.TVDBID = int(tvdbID.Int64)
		}
		if imdbID.Valid {
			log.IMDBID = imdbID.String
		}
		if jobID.Valid {
			log.JobID = jobID.String
		}
		if posterURL.Valid {
			log.PosterURL = posterURL.String
		}
		if score.Valid {
			log.Score = score.Float64
		}
		if rank.Valid {
			log.Rank = int(rank.Int64)
		}
		if message.Valid {
			log.Message = message.String
		}
		if filterDetails.Valid {
			log.FilterDetails = filterDetails.String
		}
		if languageValue.Valid {
			log.Language = languageValue.String
		}

		logs = append(logs, log)
	}

	return logs, rows.Err()
}

func (d *Database) GetActivityLanguages() ([]string, error) {
	rows, err := d.db.Query("SELECT DISTINCT language FROM activity_logs WHERE language IS NOT NULL AND language != '' ORDER BY language")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	languages := []string{}
	for rows.Next() {
		var language string
		if err := rows.Scan(&language); err != nil {
			return nil, err
		}
		languages = append(languages, language)
	}
	return languages, rows.Err()
}

// GetActivityStats returns statistics about activity
func (d *Database) GetActivityStats() (map[string]any, error) {
	var totalAdded, totalFailed, totalRejected, totalSkipped, totalMovies, totalShows, recentAdded int
	err := d.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN status IN (?, ?) AND COALESCE(message, '') NOT LIKE '[DRY RUN]%' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN media_type = ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN media_type = ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status IN (?, ?) AND COALESCE(message, '') NOT LIKE '[DRY RUN]%' AND julianday(timestamp) > julianday('now', '-24 hours') THEN 1 ELSE 0 END), 0)
		FROM activity_logs`,
		enums.ActivityStatusAdded, enums.ActivityStatusRequested,
		enums.ActivityStatusFailed, enums.ActivityStatusRejected, enums.ActivityStatusSkipped,
		enums.MediaTypeMovie, enums.MediaTypeShow,
		enums.ActivityStatusAdded, enums.ActivityStatusRequested,
	).Scan(&totalAdded, &totalFailed, &totalRejected, &totalSkipped, &totalMovies, &totalShows, &recentAdded)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"total_added": totalAdded, "total_failed": totalFailed, "total_rejected": totalRejected,
		"total_skipped": totalSkipped, "total_movies": totalMovies, "total_shows": totalShows,
		"added_last_24h": recentAdded,
	}, nil
}

// GetActivityDailyCounts returns per-day activity counters for the given lookback window.
// The result uses calendar-day keys in YYYY-MM-DD format.
func (d *Database) GetActivityDailyCounts(days int) (map[string]ActivityDailyCount, error) {
	if days <= 0 {
		days = 7
	}

	start := time.Now().AddDate(0, 0, -(days - 1))
	startDay := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())

	query := `
		SELECT
			-- The local date as written. date() would convert to UTC first and
			-- move entries near midnight onto the neighbouring day.
			substr(timestamp, 1, 10) AS day,
			SUM(CASE WHEN status = ? AND COALESCE(message, '') NOT LIKE '[DRY RUN]%' THEN 1 ELSE 0 END) AS added,
			SUM(CASE WHEN status = ? AND COALESCE(message, '') NOT LIKE '[DRY RUN]%' THEN 1 ELSE 0 END) AS requested,
			SUM(CASE WHEN status = ? AND COALESCE(message, '') LIKE '[DRY RUN]%' THEN 1 ELSE 0 END) AS would_add,
			SUM(CASE WHEN status = ? AND COALESCE(message, '') LIKE '[DRY RUN]%' THEN 1 ELSE 0 END) AS would_request,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS rejected,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS skipped,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS failed
		FROM activity_logs
		WHERE timestamp >= ?
		GROUP BY day
		ORDER BY day ASC
	`

	rows, err := d.db.Query(
		query,
		enums.ActivityStatusAdded,
		enums.ActivityStatusRequested,
		enums.ActivityStatusAdded,
		enums.ActivityStatusRequested,
		enums.ActivityStatusRejected,
		enums.ActivityStatusSkipped,
		enums.ActivityStatusFailed,
		startDay,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := make(map[string]ActivityDailyCount)
	for rows.Next() {
		var day string
		var added, requested, wouldAdd, wouldAsk, rejected, skipped, failed int
		if err := rows.Scan(&day, &added, &requested, &wouldAdd, &wouldAsk, &rejected, &skipped, &failed); err != nil {
			return nil, err
		}
		result[day] = ActivityDailyCount{
			Day:          day,
			Added:        added,
			Requested:    requested,
			WouldAdd:     wouldAdd,
			WouldRequest: wouldAsk,
			Rejected:     rejected,
			Skipped:      skipped,
			Failed:       failed,
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// ClearOldLogs removes logs older than the specified number of days
func (d *Database) ClearOldLogs(daysToKeep int) (int64, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	cutoff := time.Now().AddDate(0, 0, -daysToKeep)
	var count int64
	result, err := tx.Exec("DELETE FROM activity_logs WHERE timestamp < ?", cutoff)
	if err != nil {
		return 0, err
	}
	count, err = result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`DELETE FROM selection_cycle_items WHERE cycle_id IN (
		SELECT id FROM selection_cycles WHERE started_at < ? AND status != ?
	)`, cutoff, enums.SelectionCycleRunning); err != nil {
		return 0, err
	}
	if _, err = tx.Exec("DELETE FROM selection_cycles WHERE started_at < ? AND status != ?", cutoff, enums.SelectionCycleRunning); err != nil {
		return 0, err
	}
	if _, err = tx.Exec("DELETE FROM job_runs WHERE started_at < ? AND status != ?", cutoff, enums.JobRunStatusRunning); err != nil {
		return 0, err
	}
	return count, tx.Commit()
}

// ClearActivityHistory removes Activity Entries, completed Job Runs, and completed ranked-selection history.
// Delivery memory is preserved unless explicitly requested.
func (d *Database) ClearActivityHistory(clearDeliveryMemory ...bool) (int64, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var count int64
	statements := []string{
		"DELETE FROM activity_logs",
		"DELETE FROM selection_cycle_items WHERE cycle_id IN (SELECT id FROM selection_cycles WHERE status != 'running')",
		"DELETE FROM selection_cycles WHERE status != 'running'",
		"DELETE FROM job_runs WHERE status != 'running'",
	}
	if len(clearDeliveryMemory) > 0 && clearDeliveryMemory[0] {
		statements = append(statements, "DELETE FROM delivery_memory")
	}
	for _, statement := range statements {
		result, err := tx.Exec(statement)
		if err != nil {
			return 0, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		count += rows
	}
	return count, tx.Commit()
}

// GetActivityLogByID retrieves a single activity log entry by ID
func (d *Database) GetActivityLogByID(id int64) (*ActivityLog, error) {
	query := `
		SELECT id, timestamp, run_id, job_id, job_type, media_type, title, year, tmdb_id, tvdb_id, imdb_id, poster_url, score, rank, status, message, filter_details
		FROM activity_logs
		WHERE id = ?
	`

	var log ActivityLog
	var runID, tmdbID, tvdbID, rank sql.NullInt64
	var message, imdbID, jobID, posterURL, filterDetails sql.NullString
	var score sql.NullFloat64

	err := d.db.QueryRow(query, id).Scan(
		&log.ID,
		&log.Timestamp,
		&runID,
		&jobID,
		&log.JobType,
		&log.MediaType,
		&log.Title,
		&log.Year,
		&tmdbID,
		&tvdbID,
		&imdbID,
		&posterURL,
		&score,
		&rank,
		&log.Status,
		&message,
		&filterDetails,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if tmdbID.Valid {
		log.TMDBID = int(tmdbID.Int64)
	}
	if runID.Valid {
		log.RunID = runID.Int64
	}
	if tvdbID.Valid {
		log.TVDBID = int(tvdbID.Int64)
	}
	if imdbID.Valid {
		log.IMDBID = imdbID.String
	}
	if jobID.Valid {
		log.JobID = jobID.String
	}
	if posterURL.Valid {
		log.PosterURL = posterURL.String
	}
	if score.Valid {
		log.Score = score.Float64
	}
	if rank.Valid {
		log.Rank = int(rank.Int64)
	}
	if message.Valid {
		log.Message = message.String
	}
	if filterDetails.Valid {
		log.FilterDetails = filterDetails.String
	}

	return &log, nil
}

// StartJobRun inserts a new running job run and returns its ID.
func (d *Database) StartJobRun(jobID, jobName, mediaType, mode string, startedAt time.Time) (int64, error) {
	query := `
		INSERT INTO job_runs (started_at, job_id, job_name, media_type, mode, status)
		VALUES (?, ?, ?, ?, ?, ?)
	`

	result, err := d.db.Exec(query, startedAt, jobID, jobName, mediaType, mode, enums.JobRunStatusRunning)
	if err != nil {
		return 0, err
	}

	return result.LastInsertId()
}

// CompleteJobRun marks a job run as completed/failed with final counters.
func (d *Database) CompleteJobRun(
	runID int64,
	finishedAt time.Time,
	status string,
	totalFound, passedFilters, added, requested, skipped, rejected, failed int,
	errorMessage string,
) error {
	if _, ok := enums.ParseJobRunStatus(status); !ok {
		return fmt.Errorf("invalid job run status: %s", status)
	}

	query := `
		UPDATE job_runs
		SET finished_at = ?,
			duration_ms = ?,
			status = ?,
			total_found = ?,
			passed_filters = ?,
			added = ?,
			requested = ?,
			skipped = ?,
			rejected = ?,
			failed = ?,
			error_message = ?
		WHERE id = ?
	`

	var durationMs int64
	var startedAt time.Time
	err := d.db.QueryRow("SELECT started_at FROM job_runs WHERE id = ?", runID).Scan(&startedAt)
	if err == nil {
		durationMs = finishedAt.Sub(startedAt).Milliseconds()
		durationMs = max(durationMs, 0)
	}

	_, err = d.db.Exec(
		query,
		finishedAt,
		durationMs,
		status,
		totalFound,
		passedFilters,
		added,
		requested,
		skipped,
		rejected,
		failed,
		errorMessage,
		runID,
	)
	return err
}

// GetRecentJobRuns returns recent job runs, optionally filtered by job ID.
func (d *Database) GetRecentJobRuns(limit int, jobID string) ([]JobRun, error) {
	query := `
		SELECT id, started_at, finished_at, duration_ms, job_id, job_name, media_type, mode, status,
			total_found, passed_filters, added, requested, skipped, rejected, failed, error_message
		FROM job_runs
	`
	args := []any{}

	if jobID != "" {
		query += " WHERE job_id = ?"
		args = append(args, jobID)
	}

	query += " ORDER BY started_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	runs := make([]JobRun, 0)
	for rows.Next() {
		var run JobRun
		var finishedAt sql.NullTime
		var jobIDVal, mode, errorMessage sql.NullString
		err := rows.Scan(
			&run.ID,
			&run.StartedAt,
			&finishedAt,
			&run.DurationMs,
			&jobIDVal,
			&run.JobName,
			&run.MediaType,
			&mode,
			&run.Status,
			&run.TotalFound,
			&run.PassedFilter,
			&run.Added,
			&run.Requested,
			&run.Skipped,
			&run.Rejected,
			&run.Failed,
			&errorMessage,
		)
		if err != nil {
			return nil, err
		}

		if finishedAt.Valid {
			t := finishedAt.Time
			run.FinishedAt = &t
		}
		if jobIDVal.Valid {
			run.JobID = jobIDVal.String
		}
		if mode.Valid {
			run.Mode = mode.String
		}
		if errorMessage.Valid {
			run.ErrorMessage = errorMessage.String
		}
		runs = append(runs, run)
	}

	return runs, rows.Err()
}

// UpdateActivityLogStatus updates the status and message of an activity log entry
func (d *Database) UpdateActivityLogStatus(id int64, status, message string) error {
	if _, ok := enums.ParseActivityStatus(status); !ok {
		return fmt.Errorf("invalid activity status: %s", status)
	}

	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var filterDetails sql.NullString
	if err := tx.QueryRow("SELECT filter_details FROM activity_logs WHERE id = ?", id).Scan(&filterDetails); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec("UPDATE activity_logs SET status = ?, message = ?, rejection_reason = ? WHERE id = ?",
		status, message, storedRejectionReason(status, filterDetails.String, message), id); err != nil {
		return err
	}
	if isSuccessfulDelivery(status, message) {
		var log ActivityLog
		var tmdbID, tvdbID sql.NullInt64
		var imdbID sql.NullString
		if err := tx.QueryRow("SELECT media_type, tmdb_id, tvdb_id, imdb_id FROM activity_logs WHERE id = ?", id).
			Scan(&log.MediaType, &tmdbID, &tvdbID, &imdbID); err != nil {
			return err
		}
		if tmdbID.Valid {
			log.TMDBID = int(tmdbID.Int64)
		}
		if tvdbID.Valid {
			log.TVDBID = int(tvdbID.Int64)
		}
		if imdbID.Valid {
			log.IMDBID = imdbID.String
		}
		log.Timestamp = time.Now()
		log.Status, log.Message = status, message
		if err := upsertDeliveryMemory(tx, log); err != nil {
			return err
		}
	}
	return tx.Commit()
}
