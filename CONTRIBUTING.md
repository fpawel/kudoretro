# Contributing

Thanks for taking the time to improve KudoRetro. Keep each pull request focused on one issue or change.

## Development setup

Install the Go version declared in `go.mod`. The application has no frontend build step: templates, CSS, JavaScript, and SQL are embedded in the Go binary. Run the service locally with `go run ./cmd/kudoretro` or build it with `go build ./cmd/kudoretro`.

Before opening a pull request, run the checks that cover your change:

```sh
go test ./...
golangci-lint run
make sqlc-check
make e2e-voting
```

The browser checks need Node.js, npm, Playwright's Chromium, and Docker. `make e2e-voting` starts a temporary Mailpit container and uses a temporary SQLite database. The e2e scripts save screenshots and traces under `e2e/artifacts/`.

## Project rules

- Read [ADR 0002](docs/adr/0002-anonymity-threat-model.md) before changing collection, voting, kudos, reactions, sessions, logs, or exports. Do not add data that links a participant to an anonymous entry or vote. Include tests for privacy-sensitive changes.
- The interface is desktop-only, with a minimum width of 1024 pixels. Do not add mobile layouts or test narrower screens.
- Add or change interface text through `internal/i18n`, with both English and Russian entries. Do not translate user-provided content.
- Before `v0.1.0`, schema changes can update `00001_initial.sql` and `schema/schema.sql`. After the release, never edit an existing migration; add a new migration.
- Keep buttons compact and use the existing icon-button patterns and shared e2e size checks.

## Pull requests

Use a Conventional Commit title, for example `fix(voting): restore a removed vote`. Link one issue with `Closes #123`. For interface changes, include screenshots at 1024 pixels and 1400 pixels in light and dark themes. Explain what changed and why, and mention any checks relevant to the change.
