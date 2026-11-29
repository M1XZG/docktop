# Security policy

Use [Report a vulnerability](https://github.com/M1XZG/docktop/security/advisories/new)
to contact the maintainer privately. Do not open a public issue or attach
credentials, private logs, container environment variables or Docker context
files.

Include the docktop version, OS, backend, and whether the context was local
or remote. Explain what you expected, what happened and who could be affected.
A minimal example using demo data or a disposable container is ideal.
Coordinate public disclosure with the maintainer in the private advisory.

Security fixes target the latest release. Older releases do not have a
separate maintenance branch.

## Running docktop

docktop uses your existing Docker or runC permissions. Read-only mode disables
shell and lifecycle actions in the interface; it does not restrict the
permissions of the underlying socket or remote account. Use demo mode to try
an unreviewed change without connecting it to a real engine.
