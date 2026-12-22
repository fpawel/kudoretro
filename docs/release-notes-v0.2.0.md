KudoRetro v0.2.0 moves grouping target IDs into POST bodies so standard proxy access logs do not record the card being moved. It also adds clearer instructions for backing up and restoring the SQLite database.

KudoRetro uses one SQLite database file, supports desktop screens at least 1024 pixels wide, and does not include SSO. See [ADR 0002](https://github.com/fpawel/kudoretro/blob/main/docs/adr/0002-anonymity-threat-model.md) for what the anonymity model protects and where it stops.
