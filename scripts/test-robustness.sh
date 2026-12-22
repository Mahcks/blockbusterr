#!/bin/sh
set -eu

# Run from the repository root. Go saves minimized failures in testdata/fuzz.
fuzz_time=${FUZZ_TIME:-15s}
fuzz_workers=${FUZZ_WORKERS:-2}

go test -race ./...
go test ./config -run '^$' -fuzz '^FuzzConfigParse$' -fuzztime="$fuzz_time" -parallel="$fuzz_workers"
go test ./config -run '^$' -fuzz '^FuzzSyncInterval$' -fuzztime="$fuzz_time" -parallel="$fuzz_workers"
go test ./internal/filters -run '^$' -fuzz '^FuzzRuleCombinations$' -fuzztime="$fuzz_time" -parallel="$fuzz_workers"
npm run test:browser
