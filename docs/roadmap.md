# Roadmap

This is a working plan and may change as the product develops.

SQLite remains the current database. A move to PostgreSQL is possible before the first release if it becomes necessary.

## Completed

Stages 1–4: application foundation; teams, roster, and sign-in; blind collection and SSE; base UI; anonymous kudos.

Password authentication: all accounts activate with a one-time code, set a password, sign in without SMTP, and recover access through a code sent to their confirmed address. Password resets invalidate active sessions. Administrators are roster members with voting rights and can manage member names. Email addresses are immutable; replace an unavailable or incorrect address by archiving the membership and creating a new one. Administrators cannot issue sign-in links or set another member's password.



Stage 5, Grouping: participants can group cards by dragging cards within a column, edit group titles, and remove cards. Kudos stay outside manual grouping.

Stage 5, Voting: participants get a separate vote budget for each regular column, can cast one like per card or group, and can vote for kudos recipients within the kudos column budget. The facilitator or an administrator can start and finish voting, participants can change votes until it ends, and results become visible in Discussion. Card and group results sort by vote count, then by the random order persisted once in the database.

Stage 5, Kudos reactions: participants can react to individual kudos messages during Voting and Discussion. Discussion shows reaction totals; the private reaction rows are aggregated and deleted when the discussion ends.

Stage 6, Discussion and results: facilitators can create, edit, and delete up to 30 action items during Discussion, with an optional active team member responsible. The team action-items page tracks open and completed items across retrospectives, and eligible team members can update completion from the list or an unfinished board. Finishing the discussion moves the board to a read-only Results phase and retains vote and kudos reaction totals. Results include a ranked summary of voted cards and themes, kudos recipients, action items with completion state, and a Markdown export.

## Stage: Authentication and privacy

- [ADR 0001](https://github.com/fpawel/kudoretro/blob/main/docs/adr/0001-password-authentication.md) is implemented: one password sign-in form, account activation and recovery codes, immutable email addresses, and administrator accounts with normal voting rights.
- Apply [ADR 0002](https://github.com/fpawel/kudoretro/blob/main/docs/adr/0002-anonymity-threat-model.md): [#39](https://github.com/fpawel/kudoretro/issues/39) moves anonymity keys to participant-specific secrets and encrypted sessions.

## Stage 7: Kudos history

- Add “My kudos” for participants.
- Let administrators view each person's kudos and votes received for each retro, plus changes over a selected period.
- Do not add a public ranking.

## Stage 8: Polish for v0.1.0

- Add internationalization.
- Prepare the README for a portfolio audience.
- Add a `make screenshots` script using chromedp and test data; update `docs/screenshots` once before release.
- Consolidate migrations and optionally check the schema checksum before `v0.1.0`.

## Deployment

Deploy to a virtual machine with Docker Compose, a domain, HTTPS, and `TZ=Europe/Moscow`.

## Later

Import data from RetroGemini.
