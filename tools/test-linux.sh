#!/bin/bash
# 在 Linux 容器里跑测试：在本机把各个包的测试交叉编译成 linux 测试二进制，容器里不需要装 Go。
# 用普通用户（uid 1000）跑：root 会让权限相关的测试（0600、属主保持）失真。仓库以只读方式挂载。
# 局限：交叉编译没有 cgo，所以不带 -race（交给 CI）。
# 用法：tools/test-linux.sh [镜像]   默认 public.ecr.aws/docker/library/python:3.12-slim（Debian，带 true、sleep）
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
IMAGE=${1:-public.ecr.aws/docker/library/python:3.12-slim}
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
