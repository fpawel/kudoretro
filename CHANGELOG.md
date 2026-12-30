# Changelog

## Unreleased

The read-only completion checkbox in My summary now appears before the action item text.
The CLI can import team members and job titles from a TSV roster file.

## v0.2.0

Grouping requests now send theme and card IDs in the POST body, so standard proxy access logs do not record the target card ID. The `kudoretro restore` command checks a SQLite backup and replaces the database safely while keeping a copy of the previous database.

## v0.1.0

First public release. KudoRetro supports anonymous retrospective cards, grouping and voting, kudos with reactions, team action items, English and Russian UI, and personal kudos and action-item history. It runs as a single Go binary and stores data in SQLite.

The first release is for desktop screens at least 1024 pixels wide. It uses one SQLite database file and has no SSO integration. Read [ADR 0002](docs/adr/0002-anonymity-threat-model.md) for what the anonymity model protects and where it stops.
