#!/usr/bin/env bash
# 跨平台构建脚本：在 Linux / macOS / Git Bash 中运行。
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildTime=${BUILD_TIME}"

mkdir -p dist
rm -f dist/cfnat_* dist/checksums.txt

targets=(
  "linux amd64"
  "linux arm64"
  "linux arm 7"
  "linux 386"
  "windows amd64"
  "windows arm64"
  "darwin amd64"
  "darwin arm64"
  "freebsd amd64"
)

echo "版本: ${VERSION} (${COMMIT})"
for t in "${targets[@]}"; do
  set -- $t
  os="$1"; arch="$2"; goarm="${3:-}"
  name="cfnat_${VERSION}_${os}_${arch}"
  bin="dist/${name}"
  [ "$os" = "windows" ] && bin="${bin}.exe"
  echo "  -> ${os}/${arch}${goarm:+v$goarm}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" GOARM="$goarm" \
    go build -trimpath -ldflags "$LDFLAGS" -o "$bin" .
done

cd dist
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum cfnat_* > checksums.txt
else
  shasum -a 256 cfnat_* > checksums.txt
fi
echo "完成，输出在 dist/"
