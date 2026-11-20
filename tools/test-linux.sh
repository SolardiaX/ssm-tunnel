#!/bin/bash
# Run tests in a Linux container: cross-compile each package's tests into linux test binaries locally, so the
# container needs no Go. Runs as a regular user (uid 1000): root would skew permission tests (0600, owner
# preservation). The repo is mounted read-only.
# Limitation: cross-compiling has no cgo, so no -race (left to CI).
# Usage: tools/test-linux.sh [image]   default public.ecr.aws/docker/library/debian:bookworm-slim
# The tests only need /bin/sh, true and sleep (process tests start them), which any Debian base image has.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
IMAGE=${1:-public.ecr.aws/docker/library/debian:bookworm-slim}
ARCH=$(docker image inspect "$IMAGE" --format '{{.Architecture}}' 2>/dev/null || echo arm64)
[[ "$ARCH" == "aarch64" ]] && ARCH=arm64
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT

cd "$ROOT"
for p in $(go list ./internal/...); do
  GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go test -c -o "$OUT/$(basename "$p").test" "$p" 2>&1 | grep -v 'no test files' || true
done
cat > "$OUT/run.sh" <<'RUN'
#!/bin/sh
cd /src/internal
fail=0
for t in /lt/*.test; do
  n=$(basename "$t" .test)
  mkdir -p "/tmp/home-$n"
  if out=$(cd "$n" && HOME="/tmp/home-$n" "$t" -test.count=1 2>&1); then
    echo "ok    $n"
  else
    echo "FAIL  $n"; echo "$out" | grep -E -- '--- FAIL|_test.go:[0-9]+' | head -20; fail=1
  fi
done
exit $fail
RUN
chmod +x "$OUT/run.sh"
docker run --rm --user 1000:1000 -e TMPDIR=/tmp -v "$ROOT":/src:ro -v "$OUT":/lt:ro "$IMAGE" /lt/run.sh
