#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:?Укажи каталог лицензий}
mkdir -p "$out"
cp LICENSE "$out/"
cp internal/web/ui/static/fonts/fira-code/LICENSE.txt "$out/LICENSE-FiraCode.txt"
go_root=$(go env GOROOT)
go_license="$go_root/LICENSE"
if [[ ! -f "$go_license" ]]; then go_license="$go_root/../LICENSE"; fi
cp "$go_license" "$out/LICENSE-Go.txt"
cp "$go_root/PATENTS" "$out/PATENTS-Go.txt"
for mod in github.com/santhosh-tekuri/jsonschema/v6 gopkg.in/yaml.v3 golang.org/x/text; do
  dir=$(go list -m -f '{{.Dir}}' "$mod")
  cp "$dir/LICENSE" "$out/LICENSE-${mod//\//-}.txt"
  if [[ -f "$dir/NOTICE" ]]; then cp "$dir/NOTICE" "$out/NOTICE-${mod//\//-}.txt"; fi
done
