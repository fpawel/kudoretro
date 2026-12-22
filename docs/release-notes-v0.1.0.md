KudoRetro v0.1.0 is the first public release.

It includes anonymous retrospective cards, grouping and voting, kudos with reactions, action items across retrospectives, English and Russian UI, and a personal summary of received kudos and assigned action items. It runs as a single Go binary with SQLite.

The app is desktop-only and needs a screen at least 1024 pixels wide. It uses one SQLite database file and does not include SSO. See [ADR 0002](https://github.com/fpawel/kudoretro/blob/main/docs/adr/0002-anonymity-threat-model.md) for the anonymity threat model.
