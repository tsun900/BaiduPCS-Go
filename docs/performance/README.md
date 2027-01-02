# BaiduPCS-Go performance and regression report

The local fork at `48ff0c8` was the starting point. The refactor is in `c352c10`. On this Linux host, the largest end-to-end CLI gain came from checksumming 64 small files. The same batch ran in 6.56 ms instead of 21.96 ms, a 3.345× throughput factor. Peak resident memory fell by 27.87% for that batch. No CLI scenario met the 70% peak-memory or 90% startup reduction targets.

## Process measurements

Each row uses 31 fresh processes per build after three warmups. Startup includes process creation, command execution, output to the null device and exit. The host page cache was warm. RSS is the median of the peak resident set sizes reported by Linux for the child processes.

| Command | Baseline ms | Final ms | Time saved | Baseline KiB RSS | Final KiB RSS | RSS saved |
|---|---:|---:|---:|---:|---:|---:|
| `--version` | 5.42 | 3.33 | 38.61% | 15,488 | 13,408 | 13.43% |
| `help` | 6.19 | 3.67 | 40.69% | 16,248 | 13,668 | 15.88% |
| `help download` | 5.62 | 3.55 | 36.88% | 15,492 | 13,660 | 11.83% |
| `config` | 8.00 | 3.89 | 51.42% | 17,536 | 13,984 | 20.26% |
| `sumfile`, 64 × 4 KiB | 21.96 | 6.56 | 70.10% | 20,452 | 14,752 | 27.87% |

[Raw process samples](paired/cli.csv) and [medians and p95 values](paired/summary.csv) include every run. Percentages use unrounded medians. A 200% increase in throughput requires a factor of 3.0 or higher for the same work.

## Component measurements

Each row uses seven runs per build. B/op counts cumulative heap allocations during one benchmark operation. A drop in B/op does not establish the same reduction in process memory.

| Workload | Baseline ms | Final ms | Throughput factor | Baseline B/op | Final B/op |
|---|---:|---:|---:|---:|---:|
| 4 KiB file, all three checksums | 0.1593 | 0.0092 | 17.39× | 1,049,555 | 4,632 |
| First 256 KiB of a 32 MiB file | 4.172 | 0.261 | 15.97× | 1,049,368 | 131,608 |
| Full 32 MiB file, all checksums | 32.55 | 32.31 | 1.01× | 1,049,508 | 131,608 |
| 32 MiB file in eight 4 MiB blocks | 9.97 | 8.33 | 1.20× | 16,780,013 | 526,144 |
| Prepare 1,024 pending upload blocks | 4.766 | 0.068 | 69.88× | 67,380,545 | 173,313 |
| 1 MiB HTTP download, four workers | 1,002.85 | 3.36 | 298.42× | 2,622,328 | 2,535,656 |
| 1 MiB PCS-style download, one worker | 1,002.14 | 2.35 | 426.74× | 1,700,064 | 1,535,680 |

Both downloads used a local HTTP server, an in-memory destination, a temporary checkpoint file and a byte comparison. The single-worker case starts with the client's 32 KiB probe. The old monitor checked completion once per second. Removing that delay accounts for most of the gain on these short transfers. These measurements say nothing about sustained Baidu bandwidth or account limits.

The upload benchmark constructs the worker list for a synthetic 4 GiB file. It excludes file reads and transmission. Buffers now appear when a worker reads data and are released after an attempt. Full-file checksum time differed by just 0.73%, too little here to claim a meaningful speedup.

## What changed across the three passes

1. [Initial measurements](before/) and [first pass](round1/) exposed a full-file read for prefix-only checksums, oversized per-file and per-worker buffers, and the completion timer. The first pass bounded reads, stopped on truncation, simplified config decoding and switched the download monitor to worker notifications.
2. [Second pass](round2/) split the CLI entry point into command groups and an interactive shell. Upload attempts now use request contexts, reset buffered reads on retry and avoid allocating a buffer for every pending block. The upload-plan baseline was added before changing that subsystem. Two direct dependencies were replaced with Go standard library calls.
3. The final pass checked the actual PCS probe path, synchronized range generation and checkpoint snapshots, and revised the config table. It also covered missing size headers, invalid offsets and canceled transfers. The supplemental probe baseline used the original source archive. [Final paired measurements](paired/) use the same benchmark code on both revisions. Earlier rounds are diagnostic runs, separate from the final comparison.

## Compatibility and regression coverage

The [baseline inventory](before/commands.txt) lists 34 visible top-level commands, including help, and 17 subcommands with aliases. The hidden `quit` / `exit` command remains registered. The [original help](before/help.png), [download help](before/download.png) and [config](before/config.png) screenshots came from isolated pseudo-terminal sessions rendered with libvterm. The [revised config view](after/config.png) wraps long values. For this fixture the maximum line width fell from 376 to 114 columns. A narrower terminal may still wrap. Redirected output retains the original layout.

| Check | Result | Scope |
|---|---|---|
| [Baseline regression run](before/regression.txt) | Four packages failed | Invalid numeric app ID conversion, obsolete downloader tests and two developer-specific file paths. Three external-service tests were excluded from this run. |
| [CLI comparison](after/compatibility.tsv) | 92/92 identical | Byte comparisons of redirected stdout, stderr and exit status, including help, local config, logged-out queries and a local file checksum. |
| [Full tests and Go race detector](after/tests.tsv) | 51 top-level tests, 62 including subtests, passed in each run | 23 packages ran tests. The 21 package-level skips had no tests to execute. The ordinary and race runs produced identical outcome lists. |
| [Stress run](after/stress.txt) | Five packages passed 25 repetitions with the race detector | Parallel HTTP downloads, adaptive routing, upload retry and cancellation, range generation and rate limiting. The parallel test launched 200 downloads across these repetitions. |
| Static checks | Passed | Go vet, module verification, tidy diff and ShellCheck on the benchmark script. |
| [Packaging](after/packages.txt) | Nine builds and archive checks passed | Linux amd64, arm64, 386 and armv7, macOS amd64 and arm64, Windows amd64, arm64 and 386. Only the Linux amd64 archive was launched. Its version and `--no-smart` help flag matched the build. |

The suite now uses local fixtures in place of public IP queries and third-party executable downloads. Tests cover short writes, 404 responses, zero or unknown content length, incomplete checkpoints, JSON and protobuf resume state, stale upload buffers, graceful stop, concurrent range allocation and truncated source files. Config errors still stop commands that require configuration. Help and version can run without loading the config file. A malformed upload database or download checkpoint can now produce an explicit error to preserve existing progress.

## Reproduction and remaining work

The host was WSL Linux amd64 on an AMD Ryzen 9 7945HX3D using Go 1.27.5 and `GOMAXPROCS=4`. The benchmark script builds both binaries with VCS stamping disabled, rotates execution order and uses a disposable configuration. It needs the baseline Git object, a Linux Go toolchain, module access and loopback networking. Run from the repository root.

```bash
export GOMAXPROCS=4
export BAIDUPCS_GO_CONFIG_DIR="$PWD/.pcs-test/regression"
mkdir -p "$BAIDUPCS_GO_CONFIG_DIR"
scripts/benchmark.sh 48ff0c88477a8eb6789687e65ace06b49e063da9 .pcs-test/repeat
go test -mod=readonly -count=1 -timeout=90s ./...
go test -mod=readonly -race -count=1 -timeout=120s ./...
go test -race -count=25 -timeout=90s ./requester/downloader ./requester/uploader ./internal/pcsfunctions/pcsdownload ./requester/transfer ./requester/rio/speeds
go vet -mod=readonly ./...
go mod verify
go mod tidy -diff
```

Group [baseline](paired/base.txt) and [final](paired/final.txt) results by benchmark name. Compute each metric's median independently. Savings equal 100 × (1 − final / baseline). Throughput factors equal baseline time / final time. The nearest-rank p95 is the maximum with seven samples. No runs were discarded. These are local samples without a statistical significance test.

Authenticated login, cloud file operations, real uploads, cross-provider failover and multi-hour transfers remain unverified. The actual service may impose different limits and retry behavior. Further work should measure long transfers on disk, profile package initialization and test the Windows and macOS executables on their native systems. The current results cannot establish a project-wide speed or memory guarantee.
