#!/usr/bin/env bash
# Runs the end-to-end tests in tests/e2e: builds Blockbusterr's image, starts
# it with throwaway Radarr, Sonarr, Jellyfin and Seerr (tests/e2e/compose.yaml),
# runs the tests, then removes every container and volume it created.
#
#   scripts/test-e2e.sh [go test flags, e.g. -run TestDirectMovies]
#
# Environment:
#   E2E_BLOCKBUSTERR_IMAGE  test this image instead of building one
#   E2E_RADARR_IMAGE, E2E_SONARR_IMAGE, E2E_SEERR_IMAGE, E2E_JELLYFIN_IMAGE
#                           test other service versions (see compose.yaml)
#   E2E_ARTIFACTS           directory for service logs (default: test-results/e2e)
#   E2E_KEEP=1              leave the environment running afterwards
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
compose_file="$root/tests/e2e/compose.yaml"
project="blockbusterr-e2e-$$"
artifacts=${E2E_ARTIFACTS:-$root/test-results/e2e}
dc() { docker compose -f "$compose_file" -p "$project" "$@"; }

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    mkdir -p "$artifacts"
    for service in blockbusterr radarr sonarr seerr jellyfin faketmdb; do
      dc logs --no-color "$service" >"$artifacts/$service.log" 2>&1 || true
    done
    echo "End-to-end tests failed; service logs are in $artifacts" >&2
  fi
  if [ "${E2E_KEEP:-}" = 1 ]; then
    echo "Leaving the environment running: docker compose -f $compose_file -p $project down -v" >&2
  else
    dc down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT INT TERM

if [ -z "${E2E_BLOCKBUSTERR_IMAGE:-}" ]; then
  # A real version, not "dev": development builds never add or request.
  docker build -q -t blockbusterr:e2e --build-arg VERSION=v0.0.0-e2e --build-arg COMMIT=e2e "$root" >/dev/null
fi

# Registries sometimes reset or rate-limit a pull; try three times before failing.
pull_services="radarr sonarr jellyfin seerr"
if [ -n "${E2E_BLOCKBUSTERR_IMAGE:-}" ]; then pull_services="$pull_services blockbusterr"; fi
for attempt in 1 2 3; do
  # shellcheck disable=SC2086 # one word per service
  if dc pull --quiet $pull_services; then break; fi
  if [ "$attempt" = 3 ]; then echo "Pulling the service images failed three times" >&2; exit 1; fi
  echo "Pulling the service images failed; retrying in $((attempt * 15))s" >&2
  sleep $((attempt * 15))
done

dc up -d --build --quiet-pull >/dev/null

address() { echo "http://$(dc port "$1" "$2")"; }
export E2E_COMPOSE_FILE=$compose_file E2E_PROJECT=$project
E2E_BLOCKBUSTERR_URL=$(address blockbusterr 9090)
E2E_RADARR_URL=$(address radarr 7878)
E2E_SONARR_URL=$(address sonarr 8989)
E2E_JELLYFIN_URL=$(address jellyfin 8096)
E2E_SEERR_URL=$(address seerr 5055)
E2E_TMDB_URL=$(address faketmdb 8080)
export E2E_BLOCKBUSTERR_URL E2E_RADARR_URL E2E_SONARR_URL E2E_JELLYFIN_URL E2E_SEERR_URL E2E_TMDB_URL

cd "$root"
go test -tags e2e -count=1 -timeout 30m -v "$@" ./tests/e2e/
