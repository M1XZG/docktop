# Contributing to docktop

Fork the repository, create a branch from `main` and open a pull request back
to `M1XZG/docktop:main`. Small fixes can go straight to a PR. For a new runtime
or a change to the controls, open an issue first so we can agree on the
behaviour before you build it.

## Run it locally

Use Go 1.26 or newer. Demo mode is usually enough to work on the dashboard
and does not need a Docker socket, credentials or administrator access:

```sh
go run ./cmd/docktop --demo
```

`cmd/docktop` handles command-line options, `internal/engine` reads container
data, and `internal/ui` renders it. When fixing a bug, add a test that would
have failed before the change. Before opening your PR, run:

```sh
gofmt -w cmd internal
go test ./...
go vet ./...
```

For a layout change, include the terminal dimensions and a demo screenshot.
For a runtime change, name the backend and OS you tested. Use disposable
containers for lifecycle tests; a Docker context can point at a remote host.
If you change a dependency, check whether its notices in `third_party/` need
updating.

## Review

Describe the problem, what changed and how you tried it. External PRs need a
maintainer to approve their CI run. The build runs on Linux, macOS and Windows.
Maintainers should inspect workflow changes and any scripts they invoke before
approving a run. Never run fork code against a personal Docker socket or give
it release credentials.

Contribute only work you have permission to publish under the [project
licence](LICENSE). Keep third-party notices with imported material. Our
[code of conduct](CODE_OF_CONDUCT.md) applies to issues and PRs. For
vulnerabilities, use [private reporting](SECURITY.md) instead of an issue.
