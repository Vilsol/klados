#!/usr/bin/env bash
# Builds the image of klados and starts it as deploy/kubernetes/klados.yaml does,
# as nobody, with a read-only root and a volume at /data, but on a fake cluster:
# it has to serve the page, keep its state in the volume and stop when asked to.
# Removes the container and its volume, and, unless IMAGE names one, the image.
set -euo pipefail
cd "$(dirname "$0")/.."
image=${IMAGE:-klados-check}
[ -n "${IMAGE:-}" ] || docker build -t "$image" .
fail() { echo "$*" >&2; docker logs "$id" >&2 || true; exit 1; }

id=$(docker run --rm -d --read-only --cap-drop ALL --security-opt no-new-privileges -v /data --tmpfs /tmp -p 127.0.0.1::8080 \
	"$image" --fake-cluster pods=50 --fake-cluster-state /data/fake)
trap 'docker rm -fv "$id" >/dev/null 2>&1 || true; [ -n "${IMAGE:-}" ] || docker rmi "$image" >/dev/null' EXIT
url=http://$(docker port "$id" 8080/tcp)
for _ in $(seq 60); do
	curl -fsS -m 2 "$url/healthz" >/dev/null 2>&1 && break
	sleep 0.5
done
page=$(curl -fsS -m 20 "$url/" || true)
[[ $page == *'<script'* ]] || fail "serves no page"
user=$(docker top "$id" -eo pid,uid | awk 'NR == 2 { print $2 }')
[ "$user" = 65532 ] || fail "runs as $user"
state=$(docker cp "$id:/data/fake" - | tar -t)
[[ $state == */config.json* ]] || fail "has no state in its volume"
SECONDS=0
docker stop -t 30 "$id" >/dev/null
[ "$SECONDS" -le 5 ] || { echo "took ${SECONDS}s to stop" >&2; exit 1; }
size=$(($(docker image inspect -f '{{.Size}}' "$image") / 1000000))
[ "$size" -le 150 ] || { echo "the image has $size MB" >&2; exit 1; }
echo "the image is fine ($size MB)"
