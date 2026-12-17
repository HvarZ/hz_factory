#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

tag=${1:?Укажи тег релиза}
if ! [[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || [[ "$(go run ./cmd/hz version)" != "hz $tag" ]]; then
  echo "Тег не совпадает с версией hz или не соответствует vX.Y.Z" >&2
  exit 1
fi
grep -Fq "tag: \"$tag\"" Formula/hz.rb || { echo "Обнови тег Homebrew" >&2; exit 1; }
grep -Fq "version \"${tag#v}\"" Formula/hz.rb || { echo "Обнови версию Homebrew" >&2; exit 1; }
out="dist/$tag"
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp README.md "$tmp/"
go mod download
go mod verify
bash scripts/notices.sh "$tmp"
export CGO_ENABLED=0 COPYFILE_DISABLE=1
for os in darwin linux; do
  for arch in amd64 arm64; do
    name="hz_${tag}_${os}_${arch}.tar.gz"
    echo "$name"
    GOOS=$os GOARCH=$arch go build -mod=readonly -buildvcs=false -trimpath -ldflags="-s -w" -o "$tmp/hz" ./cmd/hz
    (cd "$tmp" && tar -czf - ./*) > "$out/$name"
  done
done
cd "$out"
shasum -a 256 hz_"$tag"_*.tar.gz > SHA256SUMS
shasum -a 256 -c SHA256SUMS
