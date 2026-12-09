# Roadmap

This is a working plan and may change as the product develops.

SQLite remains the current database. A move to PostgreSQL is possible before the first release if it becomes necessary.

## Completed

Stages 1–4: application foundation; teams, roster, and sign-in; blind collection and SSE; base UI; anonymous kudos.

Participant profiles: participants can change their name and request an email change with a 24-hour confirmation link when SMTP is enabled. Administrators can edit roster names and email addresses.

Stage 5, Grouping: participants can group cards by dragging cards within a column, edit group titles, and remove cards. Kudos stay outside manual grouping.

Stage 5, Voting: participants get a separate vote budget for each regular column, can cast one like per card or group, and can vote for kudos recipients within the kudos column budget. The facilitator or an administrator can start and finish voting, participants can change votes until it ends, and results become visible in Discussion. Card and group results sort by vote count, then by the random order persisted once in the database.

## Next: Corporate identity and private participation

Review [ADR 001](decisions/001-identity-and-private-participation.md) before extending participant tracking. Deliver corporate sign-in, directory offboarding and member-based administrator permissions first. Operator-resistant voting and kudos require a separately reviewed collection architecture. The ADR defines the rollout, trust assumptions and acceptance checks.

## Stage 5, Kudos reactions

- Add a fixed set of positive reactions to individual kudos messages only: 👏, ❤️, 🔥, and 😂. Reactions are available from Voting through Results; each participant can have one reaction of each type per message, and clicking it again removes it. Participants cannot react to kudos addressed to themselves. There are no negative reactions or other reaction types.
- Choose reaction storage under ADR 001 before implementation. During Voting show only personal reactions. Publish nonzero totals from Discussion onward and keep reactions separate from votes and kudos ordering.
- Refresh reactions through the existing single `/fragment` request with `hx-swap-oob`, preserving input drafts, and extend `team seed-demo` with partial reactions.

## Stage 6: Discussion and results

- Discuss items in descending vote order.
- Add action items with an optional owner.
- Show results, including a “Sprint kudos” section ordered by votes and then by kudos count.
- Export results as Markdown.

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
