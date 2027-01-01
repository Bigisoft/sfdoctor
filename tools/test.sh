#!/bin/sh
# Runs the tests in a container. Usage:
#   tools/test.sh [go test arguments]   format, vet, tests (default ./...)
#   tools/test.sh race                  the tests with the race detector
#   tools/test.sh package               build the packages and test them installed
# Needs Docker; on Windows it goes through the WSL distribution named in WSL_DISTRO.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
if command -v wsl.exe >/dev/null 2>&1 && [ -z "${WSL_DISTRO_NAME:-}" ]; then
  export MSYS_NO_PATHCONV=1
  drive=$(echo "$ROOT" | cut -c2)
  exec wsl.exe -d "${WSL_DISTRO:-Debian}" -u root -- sh "/mnt/$drive/$(echo "$ROOT" | cut -c4-)/tools/test.sh" "$@" </dev/null
fi
IMAGE=sfdoctor-test
docker image inspect $IMAGE >/dev/null 2>&1 || docker build -q -t $IMAGE - < "$ROOT/tools/Dockerfile"
LIMITS="--cpus 4 --memory 3g"
CACHE="-v sfdoctor-mod:/go/pkg/mod -v sfdoctor-build:/root/.cache/go-build"
case "${1:-}" in
  race) what='go test -race -count=1 ./...' ;;
  *) what='bad=$(gofmt -l .); [ -z "$bad" ] || { echo "not formatted: $bad"; exit 1; }; go vet ./... && go test "$@"' ;;
esac
[ $# -gt 0 ] || set -- ./...
# the sources are read only for the container
exec docker run --rm $LIMITS $CACHE -e CI=1 -e GOFLAGS=-mod=readonly -v "$ROOT":/repo:ro -w /repo/helper \
  $IMAGE sh -c "$what" sh "$@"
