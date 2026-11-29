# docktop

**A live container dashboard for Docker and runC.**

docktop puts an arrow-key container list next to live CPU, working-set memory,
network and block-I/O charts. Inspect image, status, health, ports, networks,
mounts, process count and restart count without changing screens. Open logs and
processes from the same view. Start, stop, pause, restart or remove containers
from a confirmed action menu, or open a shell in a running container.

The interface takes cues from btop and gputaskman. Their names and projects are
references only; docktop is a separate implementation and uses no copied code
or artwork.

> Early development. Docker support is being exercised against a real Engine.
> runC is Linux-only and uses its native CLI. Some fields are unavailable when
> a runtime does not expose them; docktop reports that rather than drawing a
> misleading zero. Review commands and permissions before using lifecycle
> actions.

## Install

Prebuilt binaries for Linux, macOS and Windows (amd64 and arm64) are attached
to each [GitHub release](https://github.com/M1XZG/docktop/releases), along
with a `checksums.txt` file. They are static builds with no runtime
dependencies beyond the Docker CLI (or `runc` on Linux).

On Linux or macOS, download the archive for your platform, verify it and put
the binary on your `PATH`:

```sh
VERSION=0.1.0   # the release you want
OS=linux        # or darwin
ARCH=amd64      # or arm64
curl -LO "https://github.com/M1XZG/docktop/releases/download/v${VERSION}/docktop_${VERSION}_${OS}_${ARCH}.tar.gz"
curl -LO "https://github.com/M1XZG/docktop/releases/download/v${VERSION}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt   # macOS: shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf "docktop_${VERSION}_${OS}_${ARCH}.tar.gz" docktop
sudo install docktop /usr/local/bin/
```

The macOS binaries are not signed or notarised. If Gatekeeper blocks the
first run, clear the quarantine flag after checking the checksum:

```sh
xattr -d com.apple.quarantine /usr/local/bin/docktop
```

On Windows, download `docktop_<version>_windows_amd64.zip` (or `arm64`),
extract `docktop.exe` and run it from Windows Terminal or PowerShell.

Releases are built by GoReleaser when a `v*` tag is pushed. Running the
Release workflow manually produces a snapshot build as a workflow artifact
without publishing anything.

## Run from source

Requires Go 1.18 or newer, a Docker CLI and a reachable Docker Engine:

```sh
go run ./cmd/docktop
```

Use the Docker CLI's active context, or select a specific context:

```sh
go run ./cmd/docktop --context my-context
```

For runC, build and run on Linux, with permission to read the selected runtime
root:

```sh
go run ./cmd/docktop --backend runc
go run ./cmd/docktop --backend runc --runc-root /run/runc
```

Try the interface without Docker or runC:

```sh
go run ./cmd/docktop --demo
```

Inspect one JSON snapshot:

```sh
go run ./cmd/docktop --once
```

`--read-only` hides shell and lifecycle actions. `--shell` selects the
executable used by the shell action. Docker contexts are passed to Docker's own
CLI transport, so the active context, SSH transport, TLS and Windows named
pipes continue to work.

## Keyboard

| Key | Action |
| --- | --- |
| Up / Down, `j` / `k` | Select a container |
| Enter | Open actions, logs and process list |
| `/` or `f` | Filter by name, ID, image or Compose project |
| `Esc` | Clear the filter or close the popup |
| `s`, `r` | Cycle sort field or reverse order |
| `a` | Show running containers only |
| `1`, `2`, `3`, `4` | Show details, logs, processes or live stats |
| `z` | Zoom the detail pane over the charts |
| `e` | Open the configured shell in the selected running container |
| `Tab`, `Page Up`, `Page Down` | Focus and scroll the detail pane |
| `t` | Cycle themes |
| `o` | Open settings |
| `S` | Save filter, sorting and theme |
| `?`, `q` | Help or quit |

CPU use is expressed per core, so a multi-core container can exceed 100%.
Memory graphs autoscale to observed working-set use; the caption also shows the
reported memory limit, or the share of host memory when there is none. Network
and disk charts show rates derived from raw counter differences. The dashboard
retains up to 120 samples per visible container.

The status lines at the top borrow the idea from
[dtop](https://github.com/amir20/dtop). Below the title sit up to two rows of
gauges. The System row describes the machine docktop runs on: overall CPU and
memory with bar gauges, load average, network traffic, swap and uptime. The
Docker row (runC on that backend) totals your containers: how many are up,
their combined CPU and memory as a share of the engine's capacity, network
traffic and disk I/O. The running count sits at the right-hand edge under
Uptime. Bars turn amber from 60% and red from 85% by default, and both
thresholds can be changed in settings. On narrow terminals the less important
figures drop off so each row stays on one line.

The System row reads Linux `/proc`, so it only appears on Linux and only when
the engine is on the same machine (a `unix://` or `npipe://` endpoint). With a
remote context such as `ssh://` or `tcp://`, figures from the local machine
would describe the wrong host, so docktop leaves the row out. With Docker
Desktop the engine lives in a small VM, so the System row describes your own
machine (or WSL distribution) rather than that VM.

Chart footers add the CPU user/kernel split and throttling, the anonymous and
file-cache memory split, packet rates with error and drop counts, and IOPS
where the runtime reports them.

The Details tab lists the container's configured limits (CPU, memory, swap,
PIDs, OOM killer) and runtime settings (user, working directory, network mode,
log driver, privileged mode, read-only root filesystem, added capabilities,
last exit code, OOM kills and health-check streak). The Stats tab shows every
live counter in one place, including a per-interface network table and page
fault counts. On cgroup v2 hosts Docker does not report swap or block I/O
operation counts, so docktop says so instead of showing zero.

## Settings

Press `o` to open the settings menu. Move through it with Tab or the arrow
keys, and use Enter or Space to toggle a box or open a list. It covers the
refresh interval (any
number of seconds from 0.5 to 60), default sort and order, running-only view,
read-only mode, the shell command, whether to show the System row, the gauge
warning and critical thresholds, square or rounded borders, and the colour
theme. Save writes the file and applies everything straight away; Apply tries
the changes for this session only; Defaults restores the factory values.

The built-in themes are midnight, ember, nord, dracula, gruvbox, solarized and
mono. Picking one fills in its nine colours. Edit any of them with a hex code
(`#88c0d0`, `88c0d0` or the short `#8cd` form) and the theme becomes custom,
with a swatch beside each field showing the colour. `t` cycles through every
theme, including your custom one.

Settings live in `~/.config/docktop/config.json` on every platform, or in
`$XDG_CONFIG_HOME/docktop/config.json` when that variable is set. It is plain
JSON, so it can be edited by hand or copied between machines. Command-line
flags such as `--refresh`, `--theme`, `--read-only` and `--shell` override the
file for a single run without changing it.

## Runtime differences

Docker metrics come from the Engine API through `docker system dial-stdio`.
That connection follows the selected Docker CLI context, including its
transport. Start and stop go through the Engine API; logs, process lists and
interactive shells use the Docker CLI. Remove asks for confirmation, refuses
to force-remove a running container and leaves attached volumes intact.

runC metrics come from `runc events --stats`. runC has no general log store, so
docktop does not pretend that logs are available. Its stop action sends TERM;
the workload's OCI configuration and external logging setup remain the
operator's responsibility. runC support requires Linux and access to the runC
state root.

`go run ./cmd/docktop --once` prints a machine-readable snapshot. Builds embed
their version using `-ldflags "-X main.version=..."`.

## Development

```sh
gofmt -w cmd internal
go test ./...
go vet ./...
```

The tests cover raw-counter metric calculations, counter resets, ID validation,
config persistence and the rendered terminal layout.

## Roadmap

- More runtime integration tests on real Linux runC deployments.
- Carefully scoped remote-runtime support.
