#!/usr/bin/env bash
# Goes back to the version that ran before the last upgrade.
#
#   ./scripts/rollback.sh                  restore the previous image only
#   ./scripts/rollback.sh BACKUP.tar.gz    also restore sraakdock's database
#
# Restoring the database loses dashboard changes made since that backup. Use it
# only if the previous version does not start with the current database.
set -euo pipefail

IMAGE=sraakdock:0.1.0
PREVIOUS=sraakdock:previous
DATA=${SRAAKDOCK_DIR:-/sraakdock}

die() { echo "error: $*" >&2; exit 1; }
running() { docker ps -q --filter label=com.docker.swarm.service.name=sraakdock; }

backup=${1:-}
docker image inspect "$PREVIOUS" >/dev/null 2>&1 || die "there is no $PREVIOUS image to go back to"

if [ -n "$backup" ]; then
    tar tzf "$backup" data/sraakdock.db >/dev/null || die "$backup has no database in it"
    read -r -p "Replace the database with $backup? Later changes are lost. [y/N] " answer
    [ "$answer" = y ] || die "cancelled"
fi

trap 'docker service scale -d sraakdock=1 >/dev/null' EXIT
docker service scale sraakdock=0 >/dev/null
while [ -n "$(running)" ]; do sleep 1; done

if [ -n "$backup" ]; then
    # Keep what is being replaced. Only the database: nginx and certbot have
    # other parts of the data directory mounted.
    kept="$DATA/data/replaced-$(date +%Y%m%d-%H%M%S)"
    mkdir -m 700 "$kept"
    for f in "$DATA"/data/sraakdock.db*; do mv "$f" "$kept/"; done
    tar xzf "$backup" -C "$DATA" --wildcards 'data/sraakdock.db*'
    echo "The replaced database is in $kept"
fi

docker tag "$PREVIOUS" "$IMAGE"
docker service scale -d sraakdock=1 >/dev/null
trap - EXIT
echo "Rolled back. Check the dashboard and: docker service logs sraakdock"
