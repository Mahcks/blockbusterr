# Trying to break Blockbusterr

From the repository root:

```sh
npm ci
npx playwright install --with-deps chromium
npm run test:robustness
```

You need Go (the version in go.mod), Node, and the usual CGO build tools.
This runs all Go tests with the race detector, three 15-second fuzz campaigns,
then the desktop and narrow-screen browser suites. Failures stop the command.
The browser runner creates temporary configuration and data. It refuses to
reuse an app already listening on port 9090; don't point tests at your own
installation. Local app tests do not inherit your integration credentials.

## What gets checked

- **72 delivery combinations:** movies/shows × Radarr/Sonarr or Seerr × three
  global caps × three job caps × immediate/never repeat policies. Each case
  goes through discovery results, filtering, actual HTTP delivery to a local
  fake destination, and Job Runs. It closes and reopens SQLite, then runs
  again. Assertions check delivered identities, rejected titles, destination
  profile/folder, caps, repeat protection and history.
- **32 delivery failure cases:** each destination/media pairing gets a dropped
  connection, malformed success response, HTTP 502, 500, 408, 403, 401 and 429.
  Uncertain deliveries retain their budget reservation after reopening the
  database; explicit rejections release it. Existing tests also cover cancellation.
- **Generated inputs:** Go mutates YAML configuration, schedules, and
  rating/vote/title-exception combinations. Accepted config must survive a
  serialization/reload round trip; accepted schedules must have a future
  occurrence; rule decisions must follow an independent expected result.
- **Browser action sequences:** generated names and limits mixed with save,
  discard, failed save and reload. The first four steps always cover each
  action. Every step checks both the persisted API data and the UI. Existing
  browser tests additionally exercise fresh service setup and other workflows.

This does **not** cover every possible setting combination. The delivery
matrix injects provider results; it doesn't verify live TMDB/Trakt responses.
SQLite reopening isn't an abrupt process kill. Browser tests use dry-run
delivery; the Go matrix verifies real HTTP writes to fake destinations.
These checks complement the existing provider, container upgrade and smoke
tests. They cannot decide whether a screen makes sense to a new user.

## Run longer or change the browser sequence

```sh
FUZZ_TIME=5m FUZZ_WORKERS=4 ROBUSTNESS_SEED=42 ROBUSTNESS_STEPS=100 npm run test:robustness
```

Fuzz time is **per target**, so 5m means about 15 minutes plus Go/browser tests.
The default seed is 20260913 and the default is 12 browser actions per viewport.
Use a different seed to explore a different sequence; repeat it to replay one.
Keep the commit and viewport the same when replaying a failure.

Run just the generated browser test:

```sh
ROBUSTNESS_SEED=42 ROBUSTNESS_STEPS=100 npm run test:browser -- tests/browser/robustness.spec.js
```

Or one delivery case:

```sh
go test ./internal/services/jobs -run 'TestDeliveryCombinations/direct/movie/global=3/job=1/repeat=never$' -v
```

## Investigate a failure

Browser results in `test-results/` include the seed/action list, failed-screen
screenshot and Playwright trace. Open the trace path printed by the failed test:

```sh
npx playwright show-trace test-results/<failed-test>/trace.zip
```

Go writes minimized failing fuzz inputs under the package's
`testdata/fuzz/<target>/` directory and prints a replay command. For example:

```sh
go test ./config -run 'FuzzConfigParse/<failure-hash>'
```

Keep the failing input with the fix so normal Go tests replay it permanently.
Fuzzing limits config inputs to 64 KiB and schedules to 1 KiB to keep routine
runs bounded; it isn't a large-file stress test.

CI and release verification run the delivery matrix, short fuzz campaigns and
browser sequences (using the GitHub run ID as the browser seed). Release browser tests run against the candidate image before
publication. Failed browser artifacts and minimized fuzz inputs are uploaded.
Passing these jobs is evidence for the cases above, not a guarantee of no bugs.
