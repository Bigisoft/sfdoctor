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
if [ "${1:-}" = package ]; then
  # A machine of its own with systemd. It may change its own control groups and
  # mounts, but gets no devices and no write access to the host's kernel settings.
  box=sfdoctor-package-$$
  trap 'docker rm -f $box >/dev/null 2>&1' EXIT INT TERM
  docker run -d --name $box $LIMITS $CACHE --cgroupns private --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
    --tmpfs /run --tmpfs /run/lock -v "$ROOT":/repo:ro -e container=docker $IMAGE sh -c '
      mount -o remount,rw /sys/fs/cgroup || exit 1
      cd /etc/systemd/system
      for u in systemd-binfmt.service systemd-udevd.service systemd-sysctl.service systemd-modules-load.service \
          systemd-remount-fs.service systemd-firstboot.service proc-sys-fs-binfmt_misc.automount getty.target console-getty.service; do
        ln -sf /dev/null $u
      done
      exec /lib/systemd/systemd --unit=multi-user.target' >/dev/null
  n=0
  until docker exec $box busctl --system list >/dev/null 2>&1; do
    n=$((n + 1))
    [ $n -lt 30 ] || { echo "the test machine does not start"; docker logs $box 2>&1 | tail -20; exit 1; }
    sleep 1
  done
  docker exec -e CI=1 -e GOFLAGS=-mod=readonly $box sh /repo/tools/package.sh
  exit
fi
case "${1:-}" in
  race) what='go test -race -count=1 ./...' ;;
  *) what='bad=$(gofmt -l .); [ -z "$bad" ] || { echo "not formatted: $bad"; exit 1; }; go vet ./... && go test "$@"' ;;
esac
[ $# -gt 0 ] || set -- ./...
# the sources are read only for the container
exec docker run --rm $LIMITS $CACHE -e CI=1 -e GOFLAGS=-mod=readonly -v "$ROOT":/repo:ro -w /repo/helper \
  $IMAGE sh -c "$what" sh "$@"
