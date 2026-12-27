//go:build e2e

// Package e2e runs Blockbusterr's Docker image against real, throwaway
// Radarr, Sonarr, Jellyfin and Seerr instances (see compose.yaml), with a fake
// TMDB for discovery. Run it through scripts/test-e2e.sh, which starts the
// environment, passes its addresses in E2E_* variables and removes it after.
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mahcks/blockbusterr/pkg/enums"
)

// Credentials of the throwaway services, matching compose.yaml.
const (
	radarrKey      = "e2eradarrkey000000000000000000000"
	sonarrKey      = "e2esonarrkey000000000000000000000"
	tmdbKey        = "e2e-tmdb-key"
	jellyfinUser   = "e2e"
	jellyfinPass   = "e2e-jellyfin-password"
	radarrInternal = "http://radarr:7878"
	sonarrInternal = "http://sonarr:8989"
	seerrInternal  = "http://seerr:5055"
)

// env holds the host-side addresses scripts/test-e2e.sh published.
var env struct {
	blockbusterr, radarr, sonarr, jellyfin, seerr, tmdb string
	composeFile, project                                string
	seerrAPIKey                                         string
	radarrProfile, sonarrProfile                        int
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

func TestMain(m *testing.M) {
	for name, target := range map[string]*string{
		"E2E_BLOCKBUSTERR_URL": &env.blockbusterr, "E2E_RADARR_URL": &env.radarr, "E2E_SONARR_URL": &env.sonarr,
		"E2E_JELLYFIN_URL": &env.jellyfin, "E2E_SEERR_URL": &env.seerr, "E2E_TMDB_URL": &env.tmdb,
		"E2E_COMPOSE_FILE": &env.composeFile, "E2E_PROJECT": &env.project,
	} {
		if *target = strings.TrimRight(os.Getenv(name), "/"); *target == "" {
			fmt.Fprintf(os.Stderr, "%s is not set; run the end-to-end tests with scripts/test-e2e.sh\n", name)
			os.Exit(2)
		}
	}
	if err := setUpServices(); err != nil {
		fmt.Fprintln(os.Stderr, "setting up the e2e services:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// ---- HTTP helpers ----

type apiError struct {
	Method, URL string
	Status      int
	Body        string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.URL, e.Status, e.Body)
}

// do sends a request and decodes a JSON response into out (if non-nil).
func do(client *http.Client, method, target string, headers map[string]string, body, out any) error {
	var reader io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case url.Values:
		reader, contentType = strings.NewReader(b.Encode()), "application/x-www-form-urlencoded"
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return err
		}
		reader, contentType = bytes.NewReader(data), "application/json"
	}
	req, err := http.NewRequest(method, target, reader)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return &apiError{Method: method, URL: target, Status: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s %s: decoding %q: %w", method, target, truncate(string(data), 300), err)
		}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// waitFor polls check until it returns nil or the timeout passes.
func waitFor(timeout time.Duration, what string, check func() error) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if last = check(); last == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("timed out after %s waiting for %s: %w", timeout, what, last)
}

func compose(args ...string) error {
	cmd := exec.Command("docker", append([]string{"compose", "-f", env.composeFile, "-p", env.project}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker compose %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return nil
}

// composePort returns the host address a service's port is published on.
func composePort(service string, port int) (string, error) {
	out, err := exec.Command("docker", "compose", "-f", env.composeFile, "-p", env.project, "port", service, strconv.Itoa(port)).Output()
	if err != nil {
		return "", fmt.Errorf("docker compose port %s %d: %w", service, port, err)
	}
	return "http://" + strings.TrimSpace(string(out)), nil
}

// ---- service setup ----

func setUpServices() error {
	for name, target := range map[string]string{
		"Radarr": env.radarr + "/api/v3/system/status", "Sonarr": env.sonarr + "/api/v3/system/status",
		"Jellyfin": env.jellyfin + "/System/Info/Public", "Seerr": env.seerr + "/api/v1/settings/public",
		"Blockbusterr": env.blockbusterr + "/v1/activity/runs", "fake TMDB": env.tmdb + "/_control/requests",
	} {
		headers := map[string]string{"X-Api-Key": radarrKey}
		if name == "Sonarr" {
			headers["X-Api-Key"] = sonarrKey
		}
		if err := waitFor(3*time.Minute, name, func() error { return do(httpClient, http.MethodGet, target, headers, nil, nil) }); err != nil {
			return err
		}
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"Radarr root folder", func() error { return ensureRootFolder(env.radarr, radarrKey, "/movies") }},
		{"Sonarr root folder", func() error { return ensureRootFolder(env.sonarr, sonarrKey, "/tv") }},
		{"Radarr profile", func() (err error) { env.radarrProfile, err = profileID(env.radarr, radarrKey, "HD-1080p"); return }},
		{"Sonarr profile", func() (err error) { env.sonarrProfile, err = profileID(env.sonarr, sonarrKey, "HD-1080p"); return }},
		{"Jellyfin wizard", setUpJellyfin},
		{"Seerr", setUpSeerr},
	}
	// Services can answer once and then report they're still starting, so each
	// step retries. Every step can safely run again.
	for _, step := range steps {
		if err := waitFor(2*time.Minute, step.name, step.run); err != nil {
			return err
		}
	}
	return nil
}

func ensureRootFolder(base, key, folder string) error {
	var folders []struct{ Path string }
	if err := do(httpClient, http.MethodGet, base+"/api/v3/rootfolder", map[string]string{"X-Api-Key": key}, nil, &folders); err != nil {
		return err
	}
	for _, existing := range folders {
		if existing.Path == folder {
			return nil
		}
	}
	return do(httpClient, http.MethodPost, base+"/api/v3/rootfolder", map[string]string{"X-Api-Key": key}, map[string]string{"path": folder}, nil)
}

// profileID picks a quality profile that isn't Radarr's or Sonarr's first one,
// so a test can tell a configured profile from a default.
func profileID(base, key, name string) (int, error) {
	var profiles []struct {
		ID   int
		Name string
	}
	if err := do(httpClient, http.MethodGet, base+"/api/v3/qualityprofile", map[string]string{"X-Api-Key": key}, nil, &profiles); err != nil {
		return 0, err
	}
	for _, profile := range profiles {
		if profile.Name == name {
			return profile.ID, nil
		}
	}
	return 0, fmt.Errorf("no %q quality profile among %v", name, profiles)
}

func setUpJellyfin() error {
	var info struct{ StartupWizardCompleted bool }
	if err := do(httpClient, http.MethodGet, env.jellyfin+"/System/Info/Public", nil, nil, &info); err != nil {
		return err
	}
	if info.StartupWizardCompleted {
		return nil
	}
	steps := []struct {
		path string
		body any
	}{
		{"/Startup/Configuration", map[string]string{"UICulture": "en-US", "MetadataCountryCode": "US", "PreferredMetadataLanguage": "en"}},
		{"/Startup/User", nil}, // Reading it first creates the initial user.
		{"/Startup/User", map[string]string{"Name": jellyfinUser, "Password": jellyfinPass}},
		{"/Startup/RemoteAccess", map[string]bool{"EnableRemoteAccess": true, "EnableAutomaticPortMapping": false}},
		{"/Startup/Complete", nil},
	}
	for index, step := range steps {
		method := http.MethodPost
		if index == 1 {
			method = http.MethodGet
		}
		if err := do(httpClient, method, env.jellyfin+step.path, nil, step.body, nil); err != nil {
			return err
		}
	}
	return nil
}

// seerrSession logs in to Seerr as the Jellyfin admin. Before Seerr is set up,
// the login also names the Jellyfin server and creates the admin account.
func seerrSession(firstRun bool) (*http.Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 60 * time.Second, Jar: jar}
	login := map[string]any{"username": jellyfinUser, "password": jellyfinPass}
	if firstRun {
		maps := map[string]any{"hostname": "jellyfin", "port": 8096, "useSsl": false, "urlBase": "", "email": "e2e@example.com", "serverType": 2}
		for key, value := range maps {
			login[key] = value
		}
	}
	err = do(client, http.MethodPost, env.seerr+"/api/v1/auth/jellyfin", nil, login, nil)
	if apiErr, ok := err.(*apiError); ok && firstRun && strings.Contains(apiErr.Body, "already configured") {
		// An earlier attempt got as far as naming the server.
		return seerrSession(false)
	}
	return client, err
}

func setUpSeerr() error {
	var public struct{ Initialized bool }
	if err := do(httpClient, http.MethodGet, env.seerr+"/api/v1/settings/public", nil, nil, &public); err != nil {
		return err
	}
	session, err := seerrSession(!public.Initialized)
	if err != nil {
		return err
	}
	if !public.Initialized {
		radarr := map[string]any{
			"name": "Radarr", "hostname": "radarr", "port": 7878, "apiKey": radarrKey, "useSsl": false, "baseUrl": "",
			"activeProfileId": env.radarrProfile, "activeProfileName": "HD-1080p", "activeDirectory": "/movies", "is4k": false,
			"minimumAvailability": "released", "tags": []int{}, "isDefault": true, "externalUrl": "", "syncEnabled": false,
			// No indexers exist, but never let Seerr ask Radarr to search.
			"preventSearch": true,
		}
		sonarr := map[string]any{
			"name": "Sonarr", "hostname": "sonarr", "port": 8989, "apiKey": sonarrKey, "useSsl": false, "baseUrl": "",
			"activeProfileId": env.sonarrProfile, "activeProfileName": "HD-1080p", "activeDirectory": "/tv",
			"activeAnimeProfileId": env.sonarrProfile, "activeAnimeProfileName": "HD-1080p", "activeAnimeDirectory": "/tv",
			"seriesType": "standard", "animeSeriesType": "anime", "is4k": false, "enableSeasonFolders": true,
			"tags": []int{}, "animeTags": []int{}, "isDefault": true, "externalUrl": "", "syncEnabled": false, "preventSearch": true,
		}
		for _, step := range []struct {
			path string
			body any
		}{{"/api/v1/settings/radarr", radarr}, {"/api/v1/settings/sonarr", sonarr}, {"/api/v1/settings/initialize", nil}} {
			if err := do(session, http.MethodPost, env.seerr+step.path, nil, step.body, nil); err != nil {
				return err
			}
		}
	}
	var main struct{ APIKey string }
	if err := do(session, http.MethodGet, env.seerr+"/api/v1/settings/main", nil, nil, &main); err != nil {
		return err
	}
	if env.seerrAPIKey = main.APIKey; env.seerrAPIKey == "" {
		return fmt.Errorf("seerr returned no API key")
	}
	return nil
}

// ---- Radarr and Sonarr state ----

type radarrMovie struct {
	ID                  int
	Title               string
	TmdbID              int
	QualityProfileID    int
	RootFolderPath      string
	Path                string
	Monitored           bool
	MinimumAvailability string
	Tags                []int
}

type sonarrSeries struct {
	ID               int
	Title            string
	TvdbID           int
	QualityProfileID int
	RootFolderPath   string
	Path             string
	Monitored        bool
	MonitorNewItems  string
	SeasonFolder     bool
	SeriesType       string
	Seasons          []struct {
		SeasonNumber int
		Monitored    bool
	}
}

func radarrMovies(t *testing.T) []radarrMovie {
	t.Helper()
	var movies []radarrMovie
	if err := do(httpClient, http.MethodGet, env.radarr+"/api/v3/movie", map[string]string{"X-Api-Key": radarrKey}, nil, &movies); err != nil {
		t.Fatal(err)
	}
	return movies
}

func sonarrSeriesList(t *testing.T) []sonarrSeries {
	t.Helper()
	var series []sonarrSeries
	if err := do(httpClient, http.MethodGet, env.sonarr+"/api/v3/series", map[string]string{"X-Api-Key": sonarrKey}, nil, &series); err != nil {
		t.Fatal(err)
	}
	return series
}

// sonarrMonitoredEpisodes counts the series' episodes Sonarr would download,
// leaving out specials (season 0), which Sonarr's "all" doesn't monitor.
func sonarrMonitoredEpisodes(t *testing.T, seriesID int) (monitored, total int) {
	t.Helper()
	var episodes []struct {
		Monitored    bool
		SeasonNumber int
	}
	if err := do(httpClient, http.MethodGet, fmt.Sprintf("%s/api/v3/episode?seriesId=%d", env.sonarr, seriesID), map[string]string{"X-Api-Key": sonarrKey}, nil, &episodes); err != nil {
		t.Fatal(err)
	}
	for _, episode := range episodes {
		if episode.SeasonNumber == 0 {
			continue
		}
		total++
		if episode.Monitored {
			monitored++
		}
	}
	return monitored, total
}

func radarrTMDBIDs(t *testing.T) []int {
	ids := []int{}
	for _, movie := range radarrMovies(t) {
		ids = append(ids, movie.TmdbID)
	}
	slices.Sort(ids)
	return ids
}

func sonarrTVDBIDs(t *testing.T) []int {
	ids := []int{}
	for _, series := range sonarrSeriesList(t) {
		ids = append(ids, series.TvdbID)
	}
	slices.Sort(ids)
	return ids
}

// resetLibraries empties Radarr, Sonarr and Seerr, and restores the fake
// TMDB's defaults, so each test starts from nothing.
func resetLibraries(t *testing.T) {
	t.Helper()
	for _, movie := range radarrMovies(t) {
		if err := do(httpClient, http.MethodDelete, fmt.Sprintf("%s/api/v3/movie/%d?deleteFiles=true", env.radarr, movie.ID), map[string]string{"X-Api-Key": radarrKey}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, series := range sonarrSeriesList(t) {
		if err := do(httpClient, http.MethodDelete, fmt.Sprintf("%s/api/v3/series/%d?deleteFiles=true", env.sonarr, series.ID), map[string]string{"X-Api-Key": sonarrKey}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	seerr := map[string]string{"X-Api-Key": env.seerrAPIKey}
	var media struct {
		Results []struct{ ID int }
	}
	if err := do(httpClient, http.MethodGet, env.seerr+"/api/v1/media?take=500", seerr, nil, &media); err != nil {
		t.Fatal(err)
	}
	for _, item := range media.Results {
		// Deleting the media also deletes its requests.
		if err := do(httpClient, http.MethodDelete, fmt.Sprintf("%s/api/v1/media/%d", env.seerr, item.ID), seerr, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	tmdbControl(t, "/_control/reset")
}

type seerrRequest struct {
	ID     int
	Type   string
	Status int // 1 pending, 2 approved, 3 declined, 4 failed, 5 completed
	Media  struct {
		TmdbID int
		TvdbID int
		Status int
	}
}

func seerrRequests(t *testing.T) []seerrRequest {
	t.Helper()
	var page struct{ Results []seerrRequest }
	if err := do(httpClient, http.MethodGet, env.seerr+"/api/v1/request?take=100&filter=all", map[string]string{"X-Api-Key": env.seerrAPIKey}, nil, &page); err != nil {
		t.Fatal(err)
	}
	return page.Results
}

func tmdbControl(t *testing.T, pathAndQuery string) {
	t.Helper()
	if err := do(httpClient, http.MethodPost, env.tmdb+pathAndQuery, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// ---- Blockbusterr ----

// blockbusterr sends a request the way the web UI does, from its own origin.
func blockbusterr(method, path string, body, out any) error {
	return do(httpClient, method, env.blockbusterr+path, map[string]string{"Origin": env.blockbusterr}, body, out)
}

// settings is the Settings page form, filled in for the e2e services.
func settings(changes map[string]string) url.Values {
	form := url.Values{
		"tmdb.api_key":                   {tmdbKey},
		"radarr.url":                     {radarrInternal},
		"radarr.api_key":                 {radarrKey},
		"radarr.quality_profile":         {strconv.Itoa(env.radarrProfile)},
		"radarr.root_folder":             {"/movies"},
		"radarr.minimum_availability":    {"released"},
		"radarr.monitor":                 {"movieOnly"},
		"sonarr.url":                     {sonarrInternal},
		"sonarr.api_key":                 {sonarrKey},
		"sonarr.quality_profile":         {strconv.Itoa(env.sonarrProfile)},
		"sonarr.root_folder":             {"/tv"},
		"sonarr.monitor":                 {"all"},
		"jellyseerr.url":                 {seerrInternal},
		"jellyseerr.api_key":             {env.seerrAPIKey},
		"jobs.mode":                      {"direct"},
		"jobs.sync_interval":             {"24h"},
		"jobs.repeat_policy":             {"immediate"},
		"jobs.selection.members_present": {"false"},
	}
	for key, value := range changes {
		form.Set(key, value)
	}
	return form
}

func saveSettings(t *testing.T, changes map[string]string) {
	t.Helper()
	if err := blockbusterr(http.MethodPost, "/config/save", settings(changes), nil); err != nil {
		t.Fatal(err)
	}
}

type job struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	Type            string `json:"type"`
	Source          string `json:"source"`
	Media           string `json:"media"`
	Limit           int    `json:"limit"`
	Period          string `json:"period,omitempty"`
	SyncInterval    string `json:"sync_interval,omitempty"`
	Mode            string `json:"mode,omitempty"`
	Monitor         string `json:"monitor,omitempty"`
	MinAvailability string `json:"minimum_availability,omitempty"`
	DeliveryLimit   int    `json:"delivery_limit,omitempty"`
	RepeatPolicy    string `json:"repeat_policy,omitempty"`
	RuleSetID       string `json:"rule_set_id,omitempty"`
	SeriesType      string `json:"series_type,omitempty"`
	DryRun          bool   `json:"dry_run,omitempty"`
}

// createRuleSet saves a rule set for media ("movie" or "show") and removes it
// when the test ends. rules holds MovieFilters or ShowFilters fields.
func createRuleSet(t *testing.T, media string, rules map[string]any) string {
	t.Helper()
	body := map[string]any{"name": t.Name(), "media": media}
	if media == "show" {
		body["shows"] = rules
	} else {
		body["movies"] = rules
	}
	var created struct{ ID string }
	if err := blockbusterr(http.MethodPost, "/v1/rule-sets", body, &created); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blockbusterr(http.MethodDelete, "/v1/rule-sets/"+created.ID, nil, nil) })
	return created.ID
}

// createJob saves a job and removes it when the test ends.
func createJob(t *testing.T, j job) job {
	t.Helper()
	j.Enabled = true
	if j.SyncInterval == "" {
		j.SyncInterval = "24h"
	}
	if j.RepeatPolicy == "" {
		j.RepeatPolicy = "immediate"
	}
	var created job
	if err := blockbusterr(http.MethodPost, "/v1/jobs", j, &created); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blockbusterr(http.MethodDelete, "/v1/jobs/"+created.ID, nil, nil) })
	return created
}

type jobRun struct {
	ID           int64              `json:"id"`
	JobID        string             `json:"job_id"`
	Status       enums.JobRunStatus `json:"status"`
	TotalFound   int                `json:"total_found"`
	Passed       int                `json:"passed_filters"`
	Added        int                `json:"added"`
	Requested    int                `json:"requested"`
	Skipped      int                `json:"skipped"`
	Rejected     int                `json:"rejected"`
	Failed       int                `json:"failed"`
	ErrorMessage string             `json:"error_message"`
}

func jobRuns(t *testing.T, jobID string) []jobRun {
	t.Helper()
	var response struct{ Runs []jobRun }
	if err := blockbusterr(http.MethodGet, "/v1/activity/runs?job_id="+url.QueryEscape(jobID), nil, &response); err != nil {
		t.Fatal(err)
	}
	return response.Runs
}

// runJob triggers a job and waits for its Job Run to finish.
func runJob(t *testing.T, jobID string) jobRun {
	t.Helper()
	before := len(jobRuns(t, jobID))
	if err := blockbusterr(http.MethodPost, "/v1/jobs/"+jobID+"/trigger", nil, nil); err != nil {
		t.Fatal(err)
	}
	var run jobRun
	if err := waitFor(3*time.Minute, "the Job Run to finish", func() error {
		runs := jobRuns(t, jobID)
		if len(runs) <= before {
			return fmt.Errorf("no new Job Run yet")
		}
		if run = runs[0]; run.Status == enums.JobRunStatusRunning {
			return fmt.Errorf("still running")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return run
}

type activityEntry struct {
	Title   string               `json:"title"`
	TMDBID  int                  `json:"tmdb_id"`
	TVDBID  int                  `json:"tvdb_id"`
	Status  enums.ActivityStatus `json:"status"`
	Message string               `json:"message"`
}

// runActivity returns the run's Activity Entries by TMDB ID (movies) or TVDB
// ID (shows).
func runActivity(t *testing.T, runID int64, media string) map[int]activityEntry {
	t.Helper()
	var page struct {
		Logs []struct{ Log activityEntry } `json:"logs"`
	}
	if err := blockbusterr(http.MethodGet, fmt.Sprintf("/v1/activity/logs?run_id=%d&dedupe=false&pageSize=200", runID), nil, &page); err != nil {
		t.Fatal(err)
	}
	entries := map[int]activityEntry{}
	for _, group := range page.Logs {
		entry := group.Log
		id := entry.TMDBID
		if media == "show" {
			id = entry.TVDBID
		}
		if _, dup := entries[id]; dup {
			t.Errorf("run %d logged %q (%d) more than once", runID, entry.Title, id)
		}
		entries[id] = entry
	}
	return entries
}

// statuses maps each ID to its Activity Entry status, for comparing in one go.
func statuses(entries map[int]activityEntry) map[int]enums.ActivityStatus {
	result := map[int]enums.ActivityStatus{}
	for id, entry := range entries {
		result[id] = entry.Status
	}
	return result
}

func describe(entries map[int]activityEntry) string {
	lines := []string{}
	for id, entry := range entries {
		lines = append(lines, fmt.Sprintf("  %d %s: %s (%s)", id, entry.Title, entry.Status, entry.Message))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}
