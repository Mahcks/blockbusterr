package database

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

type ActivityQuery struct {
	Status    string
	MediaType string
	Job       string
	Language  string
	Search    string
	Start     *time.Time
	End       *time.Time
	RunID     *int64
	Dedupe    bool
	Sort      string
	Order     string
	Limit     int
	Offset    int
	// Reason narrows rejected items to a specific rejectionReason() category
	// (e.g. "Minimum Year"), matching what the rejection breakdown widget
	// shows. It filters on the rejection_reason column, which is classified
	// when an entry is written (see storedRejectionReason).
	Reason string
}

type ActivityLogGroup struct {
	Log     ActivityLog
	Count   int
	History []ActivityLog
	key     string
}

type ActivityPage struct {
	Groups []ActivityLogGroup
	Total  int
	Offset int
}

const activityColumns = "id, timestamp, run_id, job_id, job_type, media_type, title, language, year, tmdb_id, tvdb_id, imdb_id, poster_url, score, rank, status, message, filter_details"

// activityGroupKey defines which Activity Entries collapse into one row when
// deduplicating. It backs the generated group_key column (see
// ensureActivityGroupKeyColumn), so queries read an indexed value instead of
// rebuilding this string for every row. Changing it means dropping and
// re-adding that column.
const activityGroupKey = `media_type || '|' || CASE
	WHEN media_type = 'movie' AND COALESCE(tmdb_id, 0) > 0 THEN 'tmdb:' || tmdb_id
	WHEN media_type = 'show' AND COALESCE(tvdb_id, 0) > 0 THEN 'tvdb:' || tvdb_id
	WHEN media_type = 'show' AND COALESCE(tmdb_id, 0) > 0 THEN 'tmdb:' || tmdb_id
	ELSE lower(title) || ':' || COALESCE(year, 0)
	END || '|' || status || '|' || job_type || CASE WHEN COALESCE(run_id, 0) > 0 THEN '|run:' || run_id ELSE '' END`

func (d *Database) QueryActivity(query ActivityQuery) (ActivityPage, error) {
	if query.Limit <= 0 {
		query.Limit = 50
	}
	if query.Reason != "" {
		// Reason only ever applies to rejected items; force it regardless of
		// what status was also requested, rather than silently returning an
		// empty page for a contradictory combination.
		query.Status = string(enums.ActivityStatusRejected)
	}
	where, args := activityWhere(query)
	sortColumn := map[string]string{"score": "score", "year": "year", "title": "title"}[query.Sort]
	if sortColumn == "" {
		sortColumn = "timestamp"
	}
	collate := ""
	if sortColumn == "title" {
		collate = " COLLATE NOCASE"
	}
	order := "DESC"
	if strings.EqualFold(query.Order, "asc") {
		order = "ASC"
	}

	if !query.Dedupe {
		var total int
		if err := d.db.QueryRow("SELECT COUNT(*) FROM activity_logs"+where, args...).Scan(&total); err != nil {
			return ActivityPage{}, err
		}
		offset := boundedOffset(query.Offset, query.Limit, total)
		rows, err := d.db.Query("SELECT "+activityColumns+" FROM activity_logs"+where+" ORDER BY "+sortColumn+collate+" "+order+", id "+order+" LIMIT ? OFFSET ?", append(args, query.Limit, offset)...)
		if err != nil {
			return ActivityPage{}, err
		}
		logs, err := scanActivityLogs(rows)
		if err != nil {
			return ActivityPage{}, err
		}
		groups := make([]ActivityLogGroup, 0, len(logs))
		for _, log := range logs {
			groups = append(groups, ActivityLogGroup{Log: log, Count: 1, History: []ActivityLog{log}})
		}
		return ActivityPage{Groups: groups, Total: total, Offset: offset}, nil
	}

	var total int
	if err := d.db.QueryRow("SELECT COUNT(DISTINCT group_key) FROM "+groupCountSource(query)+where, args...).Scan(&total); err != nil {
		return ActivityPage{}, err
	}
	offset := boundedOffset(query.Offset, query.Limit, total)

	if sortColumn == "timestamp" && order == "DESC" {
		groups, err := d.newestActivityGroups(query, where, args, offset)
		if err != nil {
			return ActivityPage{}, err
		}
		if err := d.loadActivityGroupHistory(groups, where, args); err != nil {
			return ActivityPage{}, err
		}
		return ActivityPage{Groups: groups, Total: total, Offset: offset}, nil
	}

	// Rank within each group using only the indexed group_key, timestamp and
	// id (plus the sort column), pick the page of group representatives, and
	// only then load full rows for those few ids.
	rankedColumns := "id, group_key, timestamp"
	if sortColumn != "timestamp" {
		rankedColumns += ", " + sortColumn
	}
	pageSQL := `WITH ranked AS (
		SELECT ` + rankedColumns + `,
			ROW_NUMBER() OVER (PARTITION BY group_key ORDER BY timestamp DESC, id DESC) AS row_number,
			COUNT(*) OVER (PARTITION BY group_key) AS group_count
		FROM activity_logs` + where + `
	), page AS (
		SELECT id, group_key, group_count, ` + sortColumn + ` AS sort_value FROM ranked WHERE row_number = 1
		ORDER BY ` + sortColumn + collate + ` ` + order + `, id ` + order + ` LIMIT ? OFFSET ?
	) SELECT ` + qualifiedActivityColumns("a") + `, page.group_key, page.group_count
	FROM page JOIN activity_logs a ON a.id = page.id
	ORDER BY page.sort_value` + collate + ` ` + order + `, page.id ` + order
	rows, err := d.db.Query(pageSQL, append(args, query.Limit, offset)...)
	if err != nil {
		return ActivityPage{}, err
	}
	groups, err := scanActivityGroups(rows)
	if err != nil || len(groups) == 0 {
		return ActivityPage{Groups: groups, Total: total, Offset: offset}, err
	}

	if err := d.loadActivityGroupHistory(groups, where, args); err != nil {
		return ActivityPage{}, err
	}
	return ActivityPage{Groups: groups, Total: total, Offset: offset}, nil
}

// newestActivityGroups serves the default view (newest first) without ranking
// every group. A group's representative is its newest entry, so walking
// entries newest-first meets groups in page order: it stops once the page is
// filled, reading about offset+limit entries instead of the whole history.
func (d *Database) newestActivityGroups(query ActivityQuery, where string, args []any, offset int) ([]ActivityLogGroup, error) {
	// Walk the timestamp index even when a filter has its own index: picking
	// that one means sorting every match before the first row comes back. A
	// run's entries are few, so its own index is the better walk there.
	source := "activity_logs INDEXED BY idx_activity_timestamp"
	if query.RunID != nil {
		source = "activity_logs"
	}
	rows, err := d.db.Query("SELECT id, group_key FROM "+source+where+" ORDER BY timestamp DESC, id DESC", args...)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	ids := make([]any, 0, query.Limit)
	for rows.Next() && len(seen) < offset+query.Limit {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if len(seen) > offset {
			ids = append(ids, id)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []ActivityLogGroup{}, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	detailRows, err := d.db.Query("SELECT "+activityColumns+", group_key, 0 FROM activity_logs WHERE id IN ("+placeholders+") ORDER BY timestamp DESC, id DESC", ids...)
	if err != nil {
		return nil, err
	}
	return scanActivityGroups(detailRows)
}

// loadActivityGroupHistory fills each group's History, newest first, and sets
// Count from it.
func (d *Database) loadActivityGroupHistory(groups []ActivityLogGroup, where string, args []any) error {
	if len(groups) == 0 {
		return nil
	}
	keys := make([]string, len(groups))
	byKey := make(map[string]int, len(groups))
	for index := range groups {
		keys[index], byKey[groups[index].key] = groups[index].key, index
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	historyWhere := " WHERE group_key IN (" + placeholders + ")"
	if where != "" {
		historyWhere = where + " AND group_key IN (" + placeholders + ")"
	}
	historyArgs := append(append([]any{}, args...), stringsToAny(keys)...)
	historyRows, err := d.db.Query("SELECT "+activityColumns+", group_key FROM activity_logs"+historyWhere+" ORDER BY timestamp DESC, id DESC", historyArgs...)
	if err != nil {
		return err
	}
	defer func() { _ = historyRows.Close() }()
	for historyRows.Next() {
		log, key, err := scanActivityLogWithKey(historyRows)
		if err != nil {
			return err
		}
		if index, ok := byKey[key]; ok {
			groups[index].History = append(groups[index].History, log)
			groups[index].Count = len(groups[index].History)
		}
	}
	return historyRows.Err()
}

// groupCountSource picks how to count distinct groups. With no filter, or only
// status/reason, the indexes hold group_key and answer it alone. A filter no
// index covers makes the planner walk an index and read each row from it at
// random, several times slower than one pass over the table, unless a run or
// time range already narrows the rows to a few.
func groupCountSource(query ActivityQuery) string {
	uncovered := query.MediaType != "" || query.Job != "" || query.Language != "" || query.Search != ""
	narrowed := query.RunID != nil || query.Start != nil || query.End != nil
	if uncovered && !narrowed {
		return "activity_logs NOT INDEXED"
	}
	return "activity_logs"
}

func qualifiedActivityColumns(alias string) string {
	columns := strings.Split(activityColumns, ", ")
	for index := range columns {
		columns[index] = alias + "." + columns[index]
	}
	return strings.Join(columns, ", ")
}

// rejectionFilterCheck mirrors jobs.FilterCheck's JSON shape without importing
// the jobs package, which itself imports database (would be a cycle).
type rejectionFilterCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
}

// GetRejectionBreakdown tallies why rejected titles failed, from the reason
// classified when each entry was written (see storedRejectionReason).
func (d *Database) GetRejectionBreakdown() (int, map[string]int, error) {
	rows, err := d.db.Query(`SELECT COALESCE(rejection_reason, ''), COUNT(*) FROM activity_logs WHERE status = ? GROUP BY 1`, enums.ActivityStatusRejected)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = rows.Close() }()

	total, breakdown := 0, map[string]int{}
	for rows.Next() {
		var reason string
		var count int
		if err := rows.Scan(&reason, &count); err != nil {
			return 0, nil, err
		}
		if reason == "" {
			reason = "Other"
		}
		breakdown[reason] += count
		total += count
	}
	return total, breakdown, rows.Err()
}

// storedRejectionReason is the rejection_reason value written with an
// Activity Entry: its classified reason when rejected, otherwise NULL.
func storedRejectionReason(status, filterDetails, message string) sql.NullString {
	if status != string(enums.ActivityStatusRejected) {
		return sql.NullString{}
	}
	return sql.NullString{String: rejectionReason(filterDetails, message), Valid: true}
}

// rejectionReason classifies why a title was rejected. It prefers the exact
// filter recorded in filter_details at evaluation time over guessing from the
// free-text message, which is fragile and can misclassify a title whose own
// text happens to contain a keyword like "rating" or "genre". Only entries
// logged before filter_details existed fall back to the message.
//
// Results are stored in rejection_reason: bump rejectionReasonVersion when
// this classification changes so existing entries are reclassified.
func rejectionReason(filterDetails, message string) string {
	if filterDetails != "" {
		var checks []rejectionFilterCheck
		if err := json.Unmarshal([]byte(filterDetails), &checks); err == nil {
			for _, check := range checks {
				if !check.Passed && check.Name != "" {
					return humanizeReasonName(check.Name)
				}
			}
		}
	}
	return rejectionReasonFromMessage(message)
}

// humanizeReasonName presents raw filter check identifiers (e.g.
// "blacklisted_genres", used by some job executors) the same way as the
// human-written names most filters already use (e.g. "Blocked genre").
func humanizeReasonName(name string) string {
	if !strings.Contains(name, "_") {
		return name
	}
	words := strings.Split(name, "_")
	for i, word := range words {
		if word == "" {
			continue
		}
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

func rejectionReasonFromMessage(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "certification"):
		return "Content certification"
	case strings.Contains(lower, "rating"):
		return "Minimum Rating"
	case strings.Contains(lower, "country"):
		return "Allowed Countries"
	case strings.Contains(lower, "language"):
		return "Allowed Languages"
	case strings.Contains(lower, "genre"):
		return "Blacklisted Genres"
	case strings.Contains(lower, "keyword"):
		return "Blacklisted Keywords"
	case strings.Contains(lower, "runtime"):
		return "Runtime"
	case strings.Contains(lower, "year"):
		return "Release Year"
	case strings.Contains(lower, "votes"):
		return "Minimum Votes"
	case strings.Contains(lower, "network"):
		return "Blacklisted Networks"
	default:
		return "Other"
	}
}

func activityWhere(query ActivityQuery) (string, []any) {
	clauses := []string{}
	args := []any{}
	add := func(clause string, values ...any) {
		clauses, args = append(clauses, clause), append(args, values...)
	}
	if query.Status != "" {
		add("status = ?", query.Status)
	}
	if query.MediaType != "" {
		add("media_type = ?", query.MediaType)
	}
	if query.Job != "" {
		add("(job_id = ? OR job_type = ?)", query.Job, query.Job)
	}
	if query.Language != "" {
		add("language = ?", query.Language)
	}
	if query.Search != "" {
		add("instr(lower(title), lower(?)) > 0", query.Search)
	}
	if query.Start != nil {
		add("timestamp >= ?", *query.Start)
	}
	if query.End != nil {
		add("timestamp < ?", *query.End)
	}
	if query.RunID != nil {
		add("run_id = ?", *query.RunID)
	}
	if query.Reason != "" {
		add("rejection_reason = ?", query.Reason)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func boundedOffset(offset, limit, total int) int {
	if offset < 0 || total == 0 {
		return 0
	}
	if offset >= total {
		return ((total - 1) / limit) * limit
	}
	return offset
}

func stringsToAny(values []string) []any {
	result := make([]any, len(values))
	for index := range values {
		result[index] = values[index]
	}
	return result
}

func scanActivityLogs(rows *sql.Rows) ([]ActivityLog, error) {
	defer func() { _ = rows.Close() }()
	logs := []ActivityLog{}
	for rows.Next() {
		log, err := scanActivityLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	return logs, rows.Err()
}

func scanActivityGroups(rows *sql.Rows) ([]ActivityLogGroup, error) {
	defer func() { _ = rows.Close() }()
	groups := []ActivityLogGroup{}
	for rows.Next() {
		log, key, count, err := scanActivityGroup(rows)
		if err != nil {
			return nil, err
		}
		groups = append(groups, ActivityLogGroup{Log: log, Count: count, key: key, History: []ActivityLog{}})
	}
	return groups, rows.Err()
}

type rowScanner interface{ Scan(dest ...any) error }

func scanActivityLog(row rowScanner) (ActivityLog, error) {
	log, _, err := scanActivity(row, false)
	return log, err
}

func scanActivityLogWithKey(row rowScanner) (ActivityLog, string, error) {
	return scanActivity(row, true)
}

func scanActivityGroup(row rowScanner) (ActivityLog, string, int, error) {
	log, values, destinations := activityScanTargets()
	var key string
	var count int
	destinations = append(destinations, &key, &count)
	if err := row.Scan(destinations...); err != nil {
		return ActivityLog{}, "", 0, err
	}
	applyActivityScan(log, values)
	return *log, key, count, nil
}

func scanActivity(row rowScanner, withKey bool) (ActivityLog, string, error) {
	log, values, destinations := activityScanTargets()
	var key string
	if withKey {
		destinations = append(destinations, &key)
	}
	if err := row.Scan(destinations...); err != nil {
		return ActivityLog{}, "", err
	}
	applyActivityScan(log, values)
	return *log, key, nil
}

type activityNullableValues struct {
	runID, tmdbID, tvdbID, rank                                sql.NullInt64
	jobID, language, imdbID, posterURL, message, filterDetails sql.NullString
	score                                                      sql.NullFloat64
}

func activityScanTargets() (*ActivityLog, *activityNullableValues, []any) {
	log := &ActivityLog{}
	values := &activityNullableValues{}
	destinations := []any{&log.ID, &log.Timestamp, &values.runID, &values.jobID, &log.JobType, &log.MediaType, &log.Title, &values.language, &log.Year, &values.tmdbID, &values.tvdbID, &values.imdbID, &values.posterURL, &values.score, &values.rank, &log.Status, &values.message, &values.filterDetails}
	return log, values, destinations
}

func applyActivityScan(log *ActivityLog, values *activityNullableValues) {
	if values.runID.Valid {
		log.RunID = values.runID.Int64
	}
	if values.jobID.Valid {
		log.JobID = values.jobID.String
	}
	if values.language.Valid {
		log.Language = values.language.String
	}
	if values.tmdbID.Valid {
		log.TMDBID = int(values.tmdbID.Int64)
	}
	if values.tvdbID.Valid {
		log.TVDBID = int(values.tvdbID.Int64)
	}
	if values.imdbID.Valid {
		log.IMDBID = values.imdbID.String
	}
	if values.posterURL.Valid {
		log.PosterURL = values.posterURL.String
	}
	if values.score.Valid {
		log.Score = values.score.Float64
	}
	if values.rank.Valid {
		log.Rank = int(values.rank.Int64)
	}
	if values.message.Valid {
		log.Message = values.message.String
	}
	if values.filterDetails.Valid {
		log.FilterDetails = values.filterDetails.String
	}
}
