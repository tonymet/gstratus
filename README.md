# gstratus cli for Google Cloud Services

`gstratus` is an unofficial, clean-room, compiled **Go** alternative to the `gcloud` CLI. It prioritizes small static binary size, sub-10ms cold starts, zero external dependencies, and predictable latency.

> [!NOTE]
> `gstratus` is an independent, unofficial project and is not affiliated with or endorsed by Google.

## Highlights

- **Single static binary with multi-arch support (`CGO_ENABLED=0`):** ~7.1 MB stripped binary with zero external Go module dependencies.
- **Drop-in `gcloud` config & auth compatibility:** Reads `~/.config/gcloud/` INI configurations (`CLI flag > CLOUDSDK_* env > active config > default`) and resolves tokens via env/file, impersonation, `gcloud` SQLite stores (`credentials.db`, `access_tokens.db` via a pure-Go read-only B-tree reader), ADC, or GCE metadata.
- **Full CLI Arg & Output Compatibility** 
- **Shared projection engine:** Supports `--format` (`json`, `yaml`, `csv`, `table`, `value(...)`) and `--filter`.
- **Data-driven spec engine:** REST Discovery specs are pruned & compiled at build time (`cmd/specsync`) and packed into an embedded binary archive (`gstratus.specs`, `encoding/binary`) , to minimize IO & CPU during API calls.

## Performance Benchmarks

Measured with `perf stat` comparing `gstratus` against `gcloud`:

| Benchmark | Metric | `gstratus` | `gcloud` | Speedup |
| --- | --- | ---: | ---: | ---: |
| **Cold start `config get project`** | Wall time | **6.42 ms** | 589 ms | **91.7× faster** |
| **Cold start `config get project`** | CPU `task-clock` | **5.94 ms** | 447.6 ms | **75.4× less CPU** |
| **`secrets list`** *(incl. HTTPS RTT)* | Wall time | **179 ms** | 537 ms | **3.0× faster** |
| **`secrets list`** *(incl. HTTPS RTT)* | CPU `task-clock` | **36.8 ms** | 374.9 ms | **10.2× less CPU** |
| **Install size** *(static binary vs SDK)* | Disk footprint | **7.1 MB** | 672 MB | **~95× smaller** |

## Quick Start

Install the latest release (`linux`/`darwin`, `amd64`/`arm64`):

```sh
curl -fsSL https://raw.githubusercontent.com/tonymet/gstratus/master/install.sh | sh
```

Or install with Go:

```sh
go install github.com/tonymet/gstratus/cmd/gstratus@latest
```

Or build from source:

```bash
# Build static binary (runs specgen + CGO_ENABLED=0 go build)
make build

# Run unit & e2e tests
make test

# Inspect available command groups
./bin/gstratus --help
```

## Compatibility

- **Tier 1 focus:** Covers core daily ops and CI/CD (`secrets` 75%, `run` 70%, `auth` 60%, `compute` 55%, `config`/`storage` 45%, `projects` 40%, `iam` 35%, `services` 25%; `builds` and `artifacts` planned).
- **Drop-in semantics:** Reuses `~/.config/gcloud/` configs, credentials, `--format`, and `--filter`, and fails fast with exit code `2` on unimplemented commands.

See the [Tier 1 & Tier 2 Compatibility Matrix](docs/compatibility.md) for full group-by-group coverage.
