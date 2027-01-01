#!/usr/bin/env bash
# Upgrades sraakdock in place. Apps and databases keep running; only the
# dashboard is briefly unavailable. Run it on the main server, as root.
#
#   ./scripts/upgrade.sh            upgrade to the published image
#   ./scripts/upgrade.sh --build    build the latest code here instead
#   --no-pull                       leave this checkout as it is
set -euo pipefail

IMAGE=sraakdock:0.1.0
PUBLISHED=${SRAAKDOCK_IMAGE:-ghcr.io/sraakdock/sraakdock:latest}
PREVIOUS=sraakdock:previous
DATA=${SRAAKDOCK_DIR:-/sraakdock}
BACKUPS=${SRAAKDOCK_BACKUPS:-/root/sraakdock-backups}

die() { echo "error: $*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }
running() { docker ps -q --filter label=com.docker.swarm.service.name=sraakdock; }
image_id() { docker image inspect -f '{{.Id}}' "$1"; }

# Wrapped in a function so that "git pull" cannot change the script mid-run.
main() {
    local pull=1 build=0 backup old arg
    for arg in "$@"; do
        case "$arg" in
            --build) build=1 ;;
            --no-pull) pull=0 ;;
            *) die "usage: $0 [--build] [--no-pull]" ;;
        esac
    done
    cd "$(dirname "$0")/.."

    docker service inspect sraakdock >/dev/null 2>&1 ||
        die "sraakdock is not installed here, or this is not a swarm manager"
    [ -d "$DATA/data" ] || die "no data in $DATA/data (set SRAAKDOCK_DIR)"

    if [ "$pull" = 1 ]; then
        step "Pulling the latest code"
        git pull --ff-only
    fi

    old=$(image_id "$IMAGE" 2>/dev/null || true)

    if [ "$build" = 1 ]; then
        step "Building the new image (apps and dashboard keep running)"
        docker build -t "$IMAGE" \
            --build-arg COMMIT="$(git rev-parse HEAD)" \
            --build-arg COMMIT_DATE="$(TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)" .
    else
        step "Downloading $PUBLISHED (apps and dashboard keep running)"
        docker pull "$PUBLISHED"
        docker tag "$PUBLISHED" "$IMAGE"
    fi

    # Only a different image counts as a new version, so that running the
    # upgrade again does not lose the one to roll back to.
    if [ -n "$old" ] && [ "$old" != "$(image_id "$IMAGE")" ]; then
        docker tag "$old" "$PREVIOUS"
    fi

    step "Backing up $DATA"
    mkdir -p "$BACKUPS"
    chmod 700 "$BACKUPS"
    backup="$BACKUPS/sraakdock-$(date +%Y%m%d-%H%M%S).tar.gz"
    # Stopped while copying, so the database is consistent. Restart on any failure.
    trap 'docker service scale -d sraakdock=1 >/dev/null' EXIT
    docker service scale sraakdock=0 >/dev/null
    while [ -n "$(running)" ]; do sleep 1; done
    # Registry images are left out: they are large, and an upgrade never touches them.
    (umask 077 && tar czf "$backup" -C "$DATA" --exclude=data/registry/storage data)
    echo "$backup"

    step "Starting the new version"
    docker service scale -d sraakdock=1 >/dev/null
    trap - EXIT
    check

    step "Done. To go back: ./scripts/rollback.sh $backup"
}

# Succeeds once one container has stayed up for 15 seconds.
check() {
    local id last="" since=0
    for _ in $(seq 90); do
        id=$(running | head -n1)
        if [ -n "$id" ] && [ "$id" = "$last" ]; then
            since=$((since + 1))
            [ "$since" -ge 15 ] && return 0
        else
            since=0
        fi
        last=$id
        sleep 1
    done
    docker service logs --tail 30 sraakdock >&2 || true
    die "sraakdock did not stay up; see the log above, then run ./scripts/rollback.sh"
}

main "$@"
