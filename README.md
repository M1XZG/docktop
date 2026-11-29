# docktop

**A live container dashboard for Docker and runC.**

<p align="center">
  <img src="docs/images/docktop-logo.png" alt="docktop logo: a blue whale carrying container cubes with a pulse line" width="400">
</p>

docktop puts an arrow-key container list beside live CPU, memory, network and
block-I/O charts. Inspect container details, logs and processes, or manage
containers from a confirmed action menu. It runs in a terminal on Linux, macOS
and Windows, with host totals and per-container charts visible side by side.

**[Download the latest release](https://github.com/M1XZG/docktop/releases/latest)**
for your OS and architecture. No Go installation is needed to run a release.

On macOS or Linux, install from the
[M1XZG third-party Homebrew tap](https://github.com/M1XZG/homebrew-tap):

```sh
brew install m1xzg/tap/docktop
```

Homebrew adds the tap automatically, trusts only the docktop formula and
builds from source. Go is needed at build time only.

[Contributing](CONTRIBUTING.md) · [Security policy](SECURITY.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Licence](LICENSE)

![docktop demo showing container metrics and charts](docs/images/docktop-demo.png)

The screenshot uses simulated data. After extracting a release, try the
interface without Docker or runC:

```sh
./docktop --demo
```

In Windows PowerShell:

```powershell
.\docktop.exe --demo
```

To monitor live containers, install the Docker CLI and make sure it can reach a
running Docker Engine. From the extracted folder, start docktop on the CLI's
active context:

```sh
./docktop
```

To select a different Docker context:

```sh
./docktop --context my-context
```

In Windows PowerShell, start the executable from its extracted folder:

```powershell
.\docktop.exe
```

On Linux, runC is also supported:

```sh
./docktop --backend runc
```

The dashboard needs a terminal at least **80 columns by 34 rows**. The Docker
Engine must support API 1.41 or newer. For source builds, expand **Run from
source** below.

The visual style takes cues from btop and gputaskman. docktop is a separate
implementation and uses no copied code or artwork.

> runC is Linux-only and uses its native CLI. Some fields are unavailable when
> a runtime does not expose them; docktop reports that rather than drawing a
> misleading zero. Review commands and permissions before using lifecycle
> actions.

<details>
<summary>Install a release</summary>

Prebuilt binaries for Linux, macOS and Windows (amd64 and arm64) are available
from the [GitHub releases page](https://github.com/M1XZG/docktop/releases).
Each release includes a `checksums.txt` file. Builds have no runtime
dependencies beyond the Docker CLI, or `runc` on Linux.

On Linux or macOS, set `VERSION` to the release you want, then download,
verify and install the archive:

```sh
(
set -eu
VERSION=1.0.0
OS=linux        # use darwin on macOS
ARCH=amd64      # or arm64
ASSET="docktop_${VERSION}_${OS}_${ARCH}.tar.gz"
curl -fLO "https://github.com/M1XZG/docktop/releases/download/v${VERSION}/${ASSET}"
curl -fLO "https://github.com/M1XZG/docktop/releases/download/v${VERSION}/checksums.txt"
if [ "$OS" = darwin ]; then
  grep " ${ASSET}$" checksums.txt | shasum -a 256 -c -
else
  grep " ${ASSET}$" checksums.txt | sha256sum -c -
fi
tar -xzf "$ASSET" docktop
sudo install docktop /usr/local/bin/
)
```

The macOS binaries are not signed or notarised. If Gatekeeper blocks the
first run, clear the quarantine flag after checking the checksum:

```sh
xattr -d com.apple.quarantine /usr/local/bin/docktop
```

On Windows, download `docktop_<version>_windows_amd64.zip` or
`docktop_<version>_windows_arm64.zip`, extract `docktop.exe` and run it from
Windows Terminal or PowerShell.

GoReleaser publishes assets when a `v*` tag is pushed. Running the Release
workflow manually produces a snapshot build as a workflow artifact without
publishing it.

CI tests docktop and runs a demo snapshot on Linux, macOS and Windows.
Live container monitoring has been verified against Docker Engine on Linux.
It has not been verified with Docker Desktop on macOS or Windows.

</details>

<details>
<summary>Run from source</summary>

Requires Go 1.26 or newer, a Docker CLI and a reachable Docker Engine:

```sh
go run ./cmd/docktop
```

Use the Docker CLI's active context, or select a specific context:

```sh
go run ./cmd/docktop --context my-context
```

For runC, build and run on Linux with permission to read the selected runtime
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
executable used by the shell action. Docker contexts use Docker CLI transport,
including SSH, TLS and Windows named pipes.

</details>

<details>
<summary>Features and keyboard controls</summary>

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
| `Tab`, Page Up, Page Down | Focus and scroll the detail pane |
| `t` | Cycle themes |
| `o` | Open settings |
| `S` | Save filter, sorting and theme |
| `?`, `q` | Help or quit |

CPU use is expressed per core, so a multi-core container can exceed 100%.
Memory graphs autoscale to observed working-set use; captions also show the
reported memory limit, or the share of host memory when there is none. Network
and disk charts show rates derived from raw counter differences, with up to
120 samples retained per visible container.

The Details tab shows configured limits and runtime settings, including CPU,
memory, swap, PIDs, OOM behaviour, user, working directory, network mode, log
driver, capabilities, exit status and health-check state. The Stats tab
includes live counters, per-interface network data and page faults.

</details>

<details>
<summary>Dashboard and host metrics</summary>

The top status lines take inspiration from
[dtop](https://github.com/amir20/dtop). The System row shows host CPU and
memory, load average, network traffic, swap and uptime. The Docker row (or
runC row on that backend) totals container CPU, memory, network traffic and
disk I/O. The running count sits at the right edge under Uptime.

Gauge warning and critical thresholds default to 60% and 85%, and can be
changed in settings. On narrow terminals, less important figures drop off so
each row stays on one line.

The System row reads Linux `/proc`, so it appears only on Linux and when the
engine is on the same machine (`unix://` or `npipe://`). Remote contexts such
as `ssh://` or `tcp://` hide the row because local figures would describe the
wrong host. With Docker Desktop, it describes your machine or WSL
distribution, not the VM running the engine.

Chart footers add CPU user/kernel split and throttling, anonymous and file
cache memory, packet rates with error and drop counts, and IOPS where the
runtime reports them. On cgroup v2, Docker does not report swap or block I/O
operation counts, so docktop says so instead of displaying zero.

</details>

<details>
<summary>Settings</summary>

Press `o` to open the settings menu. Tab or the arrow keys move between
settings; Enter or Space toggles a checkbox or opens a list. Left and Right
move between the Save, Apply, Defaults and Cancel buttons.

The menu configures refresh interval (0.5 to 60 seconds), sort order,
running-only view, read-only mode, shell command, System row visibility, gauge
thresholds, border style and colour theme. Save writes the config and applies
it immediately; Apply changes the current session only; Defaults restores the
factory settings.

Built-in themes are midnight, ember, nord, dracula, gruvbox, solarized and
mono. Edit any of the nine colours using a hex value such as `#88c0d0`,
`88c0d0` or `#8cd`; docktop switches to the custom theme and shows a swatch
beside each colour. Press `t` to cycle through the presets and custom theme.

Settings are stored in `~/.config/docktop/config.json`, or in
`$XDG_CONFIG_HOME/docktop/config.json` when that variable is set. Command-line
flags such as `--refresh`, `--theme`, `--read-only` and `--shell` override
settings for one run without changing the file.

</details>

<details>
<summary>Runtime notes</summary>

Docker metrics come from the Engine API through `docker system dial-stdio`.
The connection follows the selected Docker CLI context and transport. Start
and stop use the Engine API; logs, process lists and interactive shells use
the Docker CLI. Remove asks for confirmation, refuses to force-remove a
running container and leaves attached volumes intact.

runC metrics come from `runc events --stats`. runC has no general log store,
so docktop does not pretend logs are available. Its stop action sends TERM;
the workload's OCI configuration and external logging setup remain the
operator's responsibility. runC support requires Linux and access to the
runC state root.

</details>

<details>
<summary>Development</summary>

```sh
gofmt -w cmd internal
go test ./...
go vet ./...
```

Tests cover raw-counter metric calculations, counter resets, ID validation,
config persistence and the rendered terminal layout.

`go run ./cmd/docktop --once` prints a machine-readable snapshot. Builds embed
their version using `-ldflags "-X main.version=..."`.

</details>

<details>
<summary>Roadmap</summary>

- More runtime integration tests on real Linux runC deployments.
- Carefully scoped remote-runtime support.

</details>

## Licence

docktop's own code is available under [BSD Zero Clause (0BSD)](LICENSE).
You can use, modify and distribute it commercially or privately without an
attribution requirement. Releases up to and including v0.4.2 were published
under MIT. The Go runtime and bundled dependencies retain their own licences;
see [third-party notices](third_party/).
