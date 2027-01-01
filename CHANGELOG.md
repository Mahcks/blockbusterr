# Changelog

All notable changes to Blockbusterr are documented here. The project follows semantic versioning.

## [Unreleased]

## [2.1.0-rc.5] - 2027-01-01

### Fixed

- **Settings set by environment variables, such as `RADARR_API_KEY` in Docker Compose, are no longer copied into the config file** when anything is saved. API keys meant to stay in Compose ended up on disk, and removing a variable later did not undo its setting. The file now keeps its own value for every overridden setting. A value an earlier version already copied stays in the file: remove it there, or in Settings, once the variable is gone.
- **Job Runs shows a run as Failed when Jellyseerr / Seerr could not be reached or rejected the API key,** with the same reason as its Activity Entries. It said Completed. A run in Seerr mode that could not check delivery history is also reported as Failed, as in Radarr and Sonarr mode.

## [2.1.0-rc.4] - 2026-12-29

### Fixed

- **New job → Custom Job** opened on a job type that could not be created, such as Most Collected without Trakt, showing "No configured source available". Job types with a configured source are now listed first, and the rest are grouped under "Needs a source in Settings".
- **Settings** can remove a saved API key, secret or password. A saved one is never shown, and leaving its field blank keeps it, so the only way to clear one, for example to stop using Trakt, was to edit the config file. Each saved key now has a **Remove** box under it. A Trakt secret left without a client ID also showed **Needs attention** with nothing on the page to fix it.
- **On phones, Settings was off the edge of the header,** and could only be reached by swiping the menu sideways. The header now shows just the logo on phones, so Jobs, Rules, Activity and Settings all fit.
- **Activity Entries on phones** showed one letter of each title, because the outcome sat beside it. The outcome now goes on its own line.
- **Activity Entries columns line up.** Outcome, Score and When shifted from row to row with the number of actions, and the grey **would request** badge ran into Score.
- **Sources are named the same way everywhere:** "TMDB" and "Trakt", not "tmdb" and "trakt", in Activity Entries, Job Runs, recipes ("Connect Trakt") and ranked selection.
- The **Last 24 Hours** card said "Recent activity" but counts only deliveries, so it showed 0 next to a page of fresh entries. It now says "Delivered".
- Key, secret and password fields said "Leave blank to keep the saved key" even with nothing saved. They now say "Enter API key" until one is saved.
- The hidden Settings save bar could be reached with the Tab key.
- **A job no longer waits on Jellyseerr / Seerr title by title when it is down.** Each title waited out a 30-second timeout, so a 50-title job took about 25 minutes, and a dry run then reported every title as **would request**. Once Seerr cannot be reached, or rejects the API key, the rest of the run is recorded as Failed with the reason, without asking again. One failed check, such as a server error, still affects only that title.
- The **Jobs setup banner** said "Create your first job" even when a discovery source or delivery service was still missing. It now names the first step still to do and links to Settings, and **Create job** opens the New job dialog instead of reloading the page.
- The **Choose File** buttons in Data and recovery match the page's other buttons.

## [2.1.0-rc.3] - 2026-12-28

### Added

- Dry run can be turned on for one job, in the job editor, or for every job, in **Settings → Automation**, without recreating the container. New custom jobs and jobs from recipes start in dry run. `BLOCKBUSTERR_DRY_RUN=true` still forces dry run for every job, and the page then says so. These switches can only add dry run: none of them can lift another.
- Every page shows a notice while dry run covers every job. Before, it appeared only on the Jobs page, so an installation left in dry run after setup looked as if it were delivering.
- Activity Entries from a dry run show **would add** or **would request** in grey instead of the normal outcome, and the outcomes chart shows simulated deliveries whenever there are any. **Add anyway** still sends for real, and says so in its confirmation while dry run is on.
- **Anticipated** jobs can use TMDB for movies, from TMDB's upcoming movies list, so a TMDB key alone is enough. Trakt is still needed for anticipated shows. Unreleased movies often have few or no ratings, so minimum rating or vote filters can skip most of them. Thanks to @Jleagle (#104).

### Fixed

- **Add anyway** on a title that Jellyseerr / Seerr has already requested, or that Radarr or Sonarr already has, says so and records the entry as Skipped, as a job would. It showed "request failed with status 409" as an error. In Seerr mode the success message says "requested" instead of "added".

## [2.1.0-rc.2] - 2026-12-27

### Fixed

- A job's schedule must now be at least 1 minute. A duration such as `1s` or `1ns` was accepted and ran the job back to back: about 15 runs a second, each calling TMDB and Radarr, Sonarr or Seerr. This applies to schedules entered now, including ranked selection. A shorter schedule saved by an earlier version, or in a backup being restored, is still accepted and runs every minute, with a warning in the log, so no job stops.
- The Activity outcomes chart counts each entry on the day it happened in Blockbusterr's time zone. With `TZ` set, entries were counted on the day in UTC: west of UTC, an evening's activity appeared on the next day's bar and was missing from today's.
- "Last 24 Hours" on the Activity page covers exactly the last 24 hours. With `TZ` set it covered from 18 to 30 hours, depending on the time zone.
- The "Latest" version in the footer is checked with GitHub at most every 6 hours instead of on every page load. GitHub allows 60 checks an hour per address, so browsing a lot showed "unavailable" and logged an error. If GitHub cannot be reached, the last known version is shown.
- **Add anyway** and **Block** in Activity now say whether they worked. A failure, such as Radarr being unreachable, showed nothing at all.
- **Add anyway** in Jellyseerr / Seerr mode records the entry as Requested instead of Added.
- **Add anyway** reports missing Radarr, Sonarr or Seerr settings, or a title without an ID, as 400 instead of 500, and failures from those services as 502.
- Testing the Jellyseerr / Seerr connection reports an unreachable or failing server as 502, like Radarr and Sonarr, instead of 500.
- The Trakt trending, popular and search API endpoints reject a `limit` that is not 1 to 1000. A negative limit crashed the request.
- Job names are limited to 200 characters when a job is created or edited. Restoring a backup still accepts longer names.
- A damaged database file is now reported at startup with a clear error that says what to do. Before, blockbusterr started silently and Job Runs could quietly fail to save.
- Test connection for Radarr and Sonarr now fails when the address belongs to the other app, for example Sonarr's URL in the Radarr settings. Before, it said the connection was successful and offered the other app's quality profiles and root folders, so every add failed later. A rejected API key now says so instead of only giving the status code.

### Security

- Updated fasthttp, the web server under Fiber, to 1.70.0 for GO-2026-4950, an authorization bypass through double-encoded paths. Blockbusterr does not use the affected code, so this is a precaution.

### Validation

- Browser tests answer GitHub's release check themselves, so they no longer fail when GitHub rate-limits the CI runner.
- The end-to-end tests retry pulling the Radarr, Sonarr, Jellyfin and Seerr images up to three times, so a registry reset or rate limit no longer fails CI.

## [2.1.0-rc.1] - 2026-12-26

### Added

- Steven Lu popular movies as a discovery source for Popular movie jobs ([#78](https://github.com/Mahcks/blockbusterr/issues/78)). It reads the same public feed as Radarr's StevenLu import list and needs no account or API key. With a TMDB API key, the year, rating, and votes the feed omits are filled in from TMDB.

### Security

- Installations without `BLOCKBUSTERR_AUTH_TOKEN` now only answer requests addressed to an IP address, `localhost`, or a local network name. This blocks DNS-rebinding attacks, where a website pointed its own domain at the server to read or change settings. Reverse-proxy and other domains can be allowed with `BLOCKBUSTERR_ALLOWED_HOSTS`.
- Updated go-sqlite3 to 1.14.55.

### Fixed

- Testing the Jellyseerr / Seerr connection now checks the API key. It reported a successful connection with a wrong key, because the status check it used does not need one.
- One title that TMDB cannot look up (for example a movie TMDB has removed) no longer fails a whole Job Run or preview. This affected every TMDB trending, popular, recommendation and list job, and any job whose rules check age certifications. The title keeps the details its list provided, and with no certification the rule's unknown-certification setting decides it. A job still fails when every lookup fails, which points at the TMDB key or TMDB itself.
- On a new installation, creating a job before saving Settings now creates the configuration file instead of failing with "no config file path set".
- An unexpected error inside a request or a job no longer stops the application. The request returns an error, the Job Run is marked failed, and scheduled jobs keep running.
- A job preview now stops where the run stops: past the job's delivery limit or the global delivery limit, titles show as skipped with the reason, instead of every accepted title being counted as ready.
- Shows added to Sonarr by a job now use season folders, as Sonarr does by default and as adding from Activity already did. Shows added by earlier versions keep their setting; change it in Sonarr's series editor if needed.
- The Activity page stays fast with a long history. With about a year of Activity Entries (600,000), the default view loads in 0.05s instead of 3s, the rejection breakdown in 0.05s instead of 0.4s without reading every entry into memory, and status, reason and search filters in 0.15s or less. The first start after upgrading builds the new indexes, which takes a few seconds on large histories.
- Auto-refresh on the Activity page pauses while the browser tab is hidden and catches up when it is shown again.
- A crash during the ranked selection cycle marks the cycle failed instead of leaving it running until restart.
- API errors use accurate status codes: a missing rule set or job returns 404, missing Radarr or Sonarr settings return 400, an item that already exists returns 409, and failures reported by Radarr, Sonarr, or Trakt return 502 instead of 500.
- `GET /v1/jobs/:job/decisions` returns the entries of the job's most recent Job Run instead of its 20 newest entries, which could span several runs.
- Page templates are no longer re-read from disk on every request outside development builds.

### Changed

- The legacy `/v1/jobs/status`, `/v1/jobs/trigger/:job`, `/v1/jobs/preview/:job`, and `/v1/jobs/:job/decisions` endpoints are deprecated and send a `Deprecation: true` header.
- Job and activity statuses are written from the shared enum constants instead of free-form strings.

### Validation

- CI also runs weekly to catch newly published vulnerabilities between releases.
- Added end-to-end tests that run Blockbusterr against real Radarr, Sonarr, Jellyfin and Seerr containers on every pull request: adding movies and shows, Seerr requests, delivery limits, repeat policies, outages, wrong keys, connection tests, dry run, and that previews match what a run does.

## [2.0.2] - 2026-12-21

### Security

- Updated Go to 1.27.5. Go 1.25 no longer receives security fixes, and the 1.25.13 build was affected by 18 reachable standard-library vulnerabilities, mostly in `net/http`.
- Updated Fiber to 2.52.16, brotli to 1.3.0, and klauspost/compress to 1.21.0 to fix excessive memory use and a panic when decompressing crafted data.
- Updated build-time frontend and documentation dependencies to clear npm advisories.

### Validation

- Added fuzzing for configuration, schedules, and rule combinations; a 72-case delivery matrix; and eight delivery failure outcomes, including 401, 408, 429, and 500 responses.
- Added a seeded browser test that replays job-editor saves, discards, failed saves, and reloads. CI and release verification run fuzzing and upload failure evidence.
- Local browser tests no longer inherit integration credentials from the developer's environment.

### Documentation

- Rewrote setup and everyday workflow guides with worked examples.

## [2.0.1] - 2026-09-12

### Fixed

- Settings can save successive changes without reloading the page.
- Radarr and Sonarr profiles and root folders load with the credentials entered during setup, before saving.
- Saved hidden credentials correctly count as configured and can be retested without re-entering keys.
- Failed option loading preserves saved defaults and displays the server error.
- Edits made during a save remain marked as unsaved.

### Validation

- Added desktop and mobile browser coverage for empty configuration, connection testing, two saves, navigation, saved credentials, and unavailable delivery services.
- Release publication now requires the browser suite to pass against the candidate Docker image.

## [2.0.0] - 2026-09-12

### Added

- Stable v2 release with reusable Rules, preview-first Jobs, ranked selection, lists/watchlists, delivery budgets, repeat handling, and configuration portability.
- Unattended v1 migration with automatic backups and versioned documentation.

### Upgrade notes

- Pin `ghcr.io/mahcks/blockbusterr:v2.0.0`; publishing stable advances `latest` from v1 to v2.
- Back up the complete data directory, start with `BLOCKBUSTERR_DRY_RUN=true`, and review migrated jobs and rules before enabling delivery.
- See the [v2 upgrade guide](https://blockbusterr.dev/getting-started/upgrading-to-v2/) for backup and rollback instructions.

### Fixed

- Health responses report the running release version rather than a stale or missing configuration version.
- Interrupted or ambiguous deliveries retain budget reservations; explicit rejections release them.
- Failed discovery initialization closes Job Runs, and cancellation preserves completed delivery totals.
- Trakt pagination preserves page offsets, incomplete OAuth responses preserve credentials, and upstream diagnostics omit untrusted response bodies.
- Configuration loading, imports, and settings reject nonfinite numbers; recovery checks cover failed backups and concurrent saves.
- Unlimited ranked selection permits job edits and configuration restore, and handles sources returning fewer candidates than minimum picks.
- Configuration imports reject empty or unrelated documents and immediately migrate legacy jobs; removed migrated title exceptions stay removed after restart.
- Show deliveries preserve repeat-protection identities and recognize older TVDB-only history when that ID is known; Sonarr title matching rejects conflicting provider IDs.
- Deliveries made without limits count toward subsequently enabled rolling budgets.
- TMDB show country filters behave consistently across discovery sources, and smart-job popularity uses stable identities in previews and execution.
- Updated documentation dependencies to clear security advisories, enabled SQLite support in production builds, and corrected release upgrade commands.

## [2.0.0-rc.1] - 2026-09-05

### Changed

- Prepared the first v2 release candidate after the beta.7 audit; stable `latest` remains on v1.
- Updated Go to 1.25.13 to address six reachable standard-library vulnerabilities.
- Pinned installation examples to the release candidate and preserved versioned documentation.

### Fixed

- Disabled jobs remain editable; smart-job tuning and recommendation seed lists restore correctly in the editor.
- List providers participate in scheduled and ranked jobs; exhausted budgets select no further winners.
- Smart jobs preserve delivery settings and apply the same adaptive rules in previews and execution.
- TMDB movie discovery includes country and runtime metadata; Trakt list pagination retains refreshed authentication.
- Configuration updates preserve concurrent changes, invalid schedules are rejected, and interrupted runs recover on restart.
- Provider transport diagnostics omit credential-bearing request URLs.
- Corrected the Science-Fiction Discovery recipe's genre filter.

## [2.0.0-beta.7] - 2026-08-09

### Added

- Added desktop and narrow-viewport browser tests for critical Jobs, Rules, Activity, and dialog workflows.
- Added release metadata validation and runtime container smoke tests before image publication.

### Changed

- V2 installation examples now use the beta channel and named Docker volumes by default.
- Release-critical GitHub Actions are pinned and local Make targets can no longer publish images.

### Fixed

- Unsaved browser edits, modal focus behavior, Activity refresh state, tab semantics, and CSV formula escaping.
- V1 upgrade testing now recovers hot SQLite sidecars reliably before validating unattended migration.

## [2.0.0-beta.6] - 2026-08-08

### Changed

- Updated Fiber and frontend dependencies to patched releases and cleared open dependency alerts.
- Added deployment guidance for common self-hosted container platforms.

## [2.0.0-beta.5] - 2026-08-07

### Added

- Added an unattended v1-to-v2 upgrade with automatic backups, ownership repair, and fail-closed migration checks.
- Added CI coverage that upgrades the published v1.5.0 image into the candidate v2 image.

## [2.0.0-beta.4] - 2026-08-05

### Added

- Added instance-wide dry-run mode across scheduled, manual, ranked-selection, and legacy execution paths.

### Changed

- Upgraded Go and restored lint, security, dependency, asset, documentation, and race-test release gates.

## [2.0.0-beta.3] - 2026-08-05

### Fixed

- Serialized job execution and made ranked selection deliver its reviewed snapshot.
- Made configuration restore atomic and delivery memory independent from Activity retention.
- Hardened provider pagination, identity, enrichment failures, duplicate classification, and token refresh.

## [2.0.0-beta.2] - 2026-08-04

### Fixed

- Cron jobs now wait for their next occurrence instead of running at startup.
- Activity job filtering now uses enabled jobs and stable job IDs.

## [2.0.0-beta.1] - 2026-08-04

### Added

- Reusable movie and show rule sets with assignment counts and revisions.
- Per-job rule assignment and one-click job-specific rule copies.
- Universal movie and show title exceptions.
- Country, language, genre, certification, network, keyword, provider ID, year, runtime, rating, and vote rules.
- Typed list and watchlist jobs for TMDB, Trakt, MDBList, and experimental public Letterboxd lists.
- Curated recipes and recommendations for common movie and show discovery jobs.
- Dynamic jobs with explicit TMDB, Simkl, or Trakt discovery sources where supported.
- Redesigned Jobs, Rules, Activity, Job Runs, and Settings workflows.
- Structured Job Run flow and outcome distribution with title-level decision details.
- Ranked selection cycles that compare candidates across participating jobs before delivery.
- Preview-first job creation, provider inspection, and disabled-by-default imports and recipes.
- Repeat handling for titles removed by another application.
- Optional owner authentication with `BLOCKBUSTERR_AUTH_TOKEN`.
- Readiness checks, local compiled assets, configuration backup/restore, complete log clearing, and improved shutdown behavior.
- Automatic migration of legacy jobs and embedded custom filters.
- Enforced per-job and global delivery budgets with rolling movie/show periods.
- Versioned portable job bundles that include their reusable rules and import disabled with fresh IDs.

### Changed

- Filters are now presented as reusable Rules while the existing documentation URL remains compatible.
- Activity terminology is standardized as Activity Entries and Job Runs.
- The application no longer requires Trakt when enabled jobs use another configured provider.
- Direct Radarr/Sonarr additions and Jellyseerr/Seerr requests remain distinct in Job Runs while combined totals are labeled Delivered.
- The settings and job editors now expose delivery mode, rule assignment, safety limits, and provider readiness more clearly.
- Documentation is versioned so stable v1 and beta v2 guidance can coexist.
- Documentation now describes Blockbusterr as the discovery and decision layer in a media automation stack.
- Sonarr lookup results now require matching provider identity before a show is treated as already present.

### Fixed

- Graceful shutdown is bounded so repeated interrupts cannot leave Blockbusterr hanging indefinitely.
- Ranked-selection participation is stored per job instead of leaking between job editors.
- Activity empty states now reflect existing Activity Entries and Job Runs correctly.
- Legacy v1 jobs and custom filters migrate into the v2 job and Rules model.
- Provider readiness warnings identify the affected enabled jobs instead of reporting misleading totals.

### Removed

- Nonfunctional aggregation-era Global Limits code, replaced by delivery-time enforcement.
- Unused template showcase components, frontend definitions, API-error wrappers, and duplicate documentation assets.

### Upgrade notes

- Back up the configuration and database together before upgrading.
- Review migrated jobs and rule assignments, then preview every enabled job.
- The beta image is published as `ghcr.io/mahcks/blockbusterr:v2.0.0-beta.1` and `ghcr.io/mahcks/blockbusterr:latest-beta`; `latest` remains on v1 until the stable release.
- See the [v2 upgrade guide](https://blockbusterr.dev/v2/getting-started/upgrading-to-v2/).

[Unreleased]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0...HEAD
[2.0.0]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-rc.1...v2.0.0
[2.0.0-rc.1]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.7...v2.0.0-rc.1
[2.0.0-beta.7]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.6...v2.0.0-beta.7
[2.0.0-beta.6]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.5...v2.0.0-beta.6
[2.0.0-beta.5]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.4...v2.0.0-beta.5
[2.0.0-beta.4]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.3...v2.0.0-beta.4
[2.0.0-beta.3]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.2...v2.0.0-beta.3
[2.0.0-beta.2]: https://github.com/Mahcks/blockbusterr/compare/v2.0.0-beta.1...v2.0.0-beta.2
[2.0.0-beta.1]: https://github.com/Mahcks/blockbusterr/compare/v1.5.0...v2.0.0-beta.1
