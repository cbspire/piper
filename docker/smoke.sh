#!/usr/bin/env bash
# Checks an image with the restrictions of docker-compose.yml: the server is
# healthy and asks for the token, and a comparison works with the Chromium
# sandbox on. Chromium does not start when it cannot have its sandbox.
#
#   ./docker/smoke.sh [image]
set -euo pipefail

image=${1:-piper}
root=$(cd "$(dirname "$0")/.." && pwd)
name=piper-smoke-$$
token=smoke-test-token-$$-only

cleanup() {
  docker rm --force --volumes "$name-web" "$name-pages" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT

fail() {
  echo "FAIL: $*" >&2
  docker logs "$name-web" >&2 2>/dev/null || true
  exit 1
}

restricted=(
  --network "$name" --read-only --tmpfs /tmp:size=1g,mode=1777 --cap-drop ALL
  --security-opt no-new-privileges:true --security-opt "seccomp=$root/docker/seccomp.json"
  --memory 4g --pids-limit 1024
)

docker network create "$name" >/dev/null
docker run -d --name "$name-pages" --network "$name" --network-alias pages \
  --volume "$root/internal/fixtures/pages:/www:ro" busybox:stable httpd -f -p 8080 -h /www >/dev/null

echo "== refuses to listen on every interface without a token"
code=0
docker run --rm "${restricted[@]}" "$image" serve --addr 0.0.0.0:7373 >/dev/null 2>&1 || code=$?
[ "$code" = 2 ] || fail "expected exit code 2, got $code"

echo "== serves, healthy, with a token"
docker run -d --name "$name-web" "${restricted[@]}" --publish 127.0.0.1::7373 --health-interval 2s \
  --env PIPER_TOKEN="$token" "$image" serve --addr 0.0.0.0:7373 >/dev/null
state=""
for _ in $(seq 30); do
  state=$(docker inspect --format '{{.State.Health.Status}}' "$name-web")
  [ "$state" = healthy ] && break
  sleep 1
done
[ "$state" = healthy ] || fail "the container is $state"
url=http://$(docker port "$name-web" 7373/tcp)
curl -fsS "$url/" | grep -q '<div id="root"' || fail "no web interface"
[ "$(curl -s -o /dev/null -w '%{http_code}' "$url/api/comparisons")" = 401 ] || fail "the API answers without a token"
curl -fsS -H "Authorization: Bearer $token" "$url/api/comparisons" >/dev/null || fail "the API refuses the token"

compare() {
  docker run --rm "${restricted[@]}" "$image" compare --verify --allow-internal pages:8080 --quiet --format json \
    "http://pages:8080/$1/reference.html" "http://pages:8080/$1/target.html"
}

echo "== compares identical pages"
code=0
out=$(compare identical) || code=$?
[ "$code" = 0 ] || fail "expected exit code 0, got $code"

echo "== compares different pages"
code=0
out=$(compare color) || code=$?
[ "$code" = 1 ] || fail "expected exit code 1, got $code"
grep -q '"status": *"confirmed"' <<<"$out" || fail "no confirmed cause in the report"

echo "OK"
