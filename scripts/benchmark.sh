#!/usr/bin/env bash
# Run from the repository root on Linux. Only the loopback benchmark uses sockets.
set -euo pipefail
ref=${1:-48ff0c88477a8eb6789687e65ace06b49e063da9}
out=${2:-.pcs-test/paired}
mkdir -p "$out"
out=$(realpath "$out")
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOMAXPROCS=4 BAIDUPCS_GO_CONFIG_DIR="$tmp/config"
mkdir -p "$tmp/src" "$tmp/base" "$tmp/final" "$tmp/config"
git archive "$ref" -- '*.go' '*.s' go.mod go.sum | tar -x -C "$tmp/src"
mkdir -p "$tmp/src/internal/benchmark"
cp internal/benchmark/performance_test.go "$tmp/src/internal/benchmark/"
cp requester/uploader/benchmark_test.go "$tmp/src/requester/uploader/"
go build -mod=readonly -o "$tmp/bench" ./scripts/benchcli
for label in base final; do
    (
        if [[ $label == base ]]; then cd "$tmp/src"; fi
        go build -buildvcs=false -mod=readonly -o "$tmp/$label/BaiduPCS-Go" .
        go test -mod=readonly -c -o "$tmp/$label/core.test" ./internal/benchmark
        go test -mod=readonly -c -o "$tmp/$label/upload.test" ./requester/uploader
    )
    : > "$out/$label.txt"
done
"$tmp/bench" "$tmp/base/BaiduPCS-Go" "$tmp/final/BaiduPCS-Go" > "$out/cli.csv"
for i in {1..7}; do
    order=(base final)
    if (( i % 2 == 0 )); then order=(final base); fi
    for label in "${order[@]}"; do
        echo "Sample $i/7 $label"
        (
            cd "$tmp/$label"
            ./core.test -test.run='^$' -test.timeout=40s -test.bench='Download|PCSProbe' -test.benchtime=1x
            ./core.test -test.run='^$' -test.timeout=40s -test.bench=Checksum -test.benchtime=250ms
            ./upload.test -test.run='^$' -test.timeout=40s -test.bench=UploadPlan -test.benchtime=250ms
        ) | sed -E 's/[[:space:]]+$//' >> "$out/$label.txt"
    done
done
