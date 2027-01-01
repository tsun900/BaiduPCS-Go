#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Build from the repository root on Linux. Each target uses its own Go dependency list.
set -euo pipefail
version=${1:?Usage: scripts/package.sh VERSION [OUTPUT_DIR]}
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-smart\.[0-9]+$ || "$version" =~ ^dev-[0-9a-f]{7,40}$ ]] || {
    echo "Invalid version: $version" >&2
    exit 2
}
out=${2:-dist}
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export CGO_ENABLED=0
goroot=$(go env GOROOT)
targets=(linux/amd64 linux/arm64 linux/386 linux/arm darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 windows/386)
for target in "${targets[@]}"; do
    export GOOS=${target%/*} GOARCH=${target#*/}
    unset GOARM
    if [[ $GOARCH == arm ]]; then export GOARM=7; fi
    name=BaiduPCS-Go
    if [[ $GOOS == windows ]]; then name+=.exe; fi
    dir="$tmp/$GOOS-$GOARCH"
    mkdir -p "$dir/debian"
    echo "Building $target ($version)"
    go build -mod=readonly -trimpath -ldflags "-s -w -X main.Version=$version" -o "$dir/$name" .
    if [[ ${GITHUB_ACTIONS:-} == true ]]; then
        go version -m "$dir/$name" | grep -F 'vcs.modified=false' >/dev/null
    fi
    cp LICENSE AUTHORS.md README.md "$dir/"
    cp debian/copyright "$dir/debian/"
    go list -mod=readonly -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}{{end}}' . | sort -u > "$tmp/modules"
    {
        printf 'Go standard library\n'
        cat "$goroot/LICENSE" "$goroot/PATENTS"
        while read -r module revision root; do
            [[ -n $module ]] || continue
            [[ -n $root && -d $root ]] || exit 1
            printf '\n\n----- %s %s -----\n' "$module" "$revision"
            found=false
            for text in LICENSE LICENSE.md LICENSE.txt license COPYING; do
                if [[ -f "$root/$text" ]]; then
                    cat "$root/$text"
                    found=true
                fi
            done
            if ! "$found"; then echo "No license found for $module" >&2; exit 1; fi
            for text in NOTICE NOTICE.txt PATENTS; do
                if [[ -f "$root/$text" ]]; then cat "$root/$text"; fi
            done
        done < "$tmp/modules"
    } > "$dir/THIRD_PARTY.txt"
    archive="$out/BaiduPCS-Go-$version-$GOOS-$GOARCH.zip"
    python3 -m zipfile -c "$archive" "$dir/$name" "$dir/LICENSE" "$dir/AUTHORS.md" "$dir/README.md" "$dir/THIRD_PARTY.txt" "$dir/debian"
    python3 -m zipfile -t "$archive"
done
(cd "$out" && sha256sum "BaiduPCS-Go-$version-"*.zip > SHA256SUMS && sha256sum --check SHA256SUMS)
