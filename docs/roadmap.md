# Roadmap

This is a working plan and may change as the product develops.

SQLite remains the current database. A move to PostgreSQL is possible before the first release if it becomes necessary.

## Completed

Stages 1–4: application foundation; teams, roster, and sign-in; blind collection and SSE; base UI; anonymous kudos.

Participant profiles: participants can change their name and request an email change with a 24-hour confirmation link when SMTP is enabled. Administrators can edit roster names and email addresses.

## Next PR

Separate `refactor(errors)` PR: replace inline static errors with sentinels, add `.golangci.yml` with `err113`, `grouper` (one `var` block per file), and `errname`, and document the rule in `AGENTS.md`.

## Stage 5: Grouping and voting

- Support the phases Collection, Grouping, Voting, Discussion, and Results. The facilitator or an administrator can skip Grouping and start Voting directly after revealing the board.
- Let participants group cards by dragging one card onto another card in the same column. A group has an editable title, and cards can be removed from a group. Kudos do not take part in manual grouping.
- Choose the card and group vote budget when Voting starts. Suggest about one third of the available items (themes plus ungrouped cards), clamped to 1–5. The facilitator can choose a budget from 1 to 10. Keep `votes_per_participant` `NULL` until Voting starts.
- Participants can cast several votes for the same card or group and withdraw votes during Voting. Hide totals from everyone until Voting ends; each participant sees only their own votes.
- Add a reversible “I’m done” action. Participants see only the completion count. The facilitator sees the count and names of participants who have not finished.
- Add separate kudos-recipient voting with a budget of two votes per participant, at most one vote for each recipient, no self-votes, and only for people who received kudos in the retro. Store these votes in `kudos_votes` and do not reveal who voted for whom.
- Sort cards and groups for Discussion by vote count, then by the random order persisted once in the database. Reloads and SSE refreshes keep the same tie-break order.
- Add a fixed set of positive reactions to individual kudos messages only: 👏, ❤️, 🔥, and 😂. Reactions are available from Voting through Results; each participant can have one reaction of each type per message, and clicking it again removes it. Participants cannot react to kudos addressed to themselves. There are no negative reactions or other reaction types.
- Store reactions in `kudos_reactions` using an HMAC key derived from the retro, participant, kudos message, and reaction type, without storing a participant ID. During Voting, show each participant only their own reactions and hide all counts. Reveal nonzero counts to everyone from Discussion onward. Reactions do not affect votes or kudos ordering, and their counts remain available in Results and future exports.
- Keep board updates on the single `/fragment` request with `hx-swap-oob`; updates must preserve input drafts. Grouping, votes, completion state, kudos votes, and reactions all refresh through the same board event.
- Extend `team seed-demo` with a Voting retro containing partial votes and reactions, and a Discussion retro with revealed vote totals and reaction counts. Future board phases and features must also be represented in the demo data.
- Update `migrations/00001_initial.sql` and `schema/schema.sql` together and keep the schema equivalence test passing.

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

## Email

In a nearby PR:

- Show the sign-in link as visible text below the button in the HTML email.
- Log successful delivery without the recipient email address.

## Deployment

Deploy to a virtual machine with Docker Compose, a domain, HTTPS, and `TZ=Europe/Moscow`.

## Later

Import data from RetroGemini.
