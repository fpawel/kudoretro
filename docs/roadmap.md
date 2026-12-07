# Roadmap

This is a working plan and may change as the product develops.

SQLite remains the current database. A move to PostgreSQL is possible before the first release if it becomes necessary.

## Completed

Stages 1–4: application foundation; teams, roster, and sign-in; blind collection and SSE; base UI; anonymous kudos.

## Next PR

Separate `refactor(errors)` PR: replace inline static errors with sentinels, add `.golangci.yml` with `err113`, `grouper` (one `var` block per file), and `errname`, and document the rule in `AGENTS.md`.

## Stage 5: Grouping and voting

- Support phase transitions from collection to grouping, voting, discussion, and results. The facilitator can skip grouping.
- Let the team group cards into themes manually. Kudos are already grouped by recipient and cannot be manually grouped.
- Set the vote limit when voting starts, not when the retro is created. Suggest one third of the number of items (themes plus cards outside themes), from 1 to 5. The facilitator can change it from 1 to 10. Keep `votes_per_participant` `NULL` until voting starts.
- Allow one vote per item and let participants remove their votes until voting ends.
- Hide totals until voting ends. No one can see who voted for which item.
- Add a reversible “I’m done” action. The facilitator sees “N of M finished” and the names of participants who are not done.
- Add separate kudos-recipient voting with a budget of two votes, at most one vote per person, no self-votes, and only for people who received kudos in the retro. Store these votes in `kudos_votes`.
- Sort items for discussion by vote count, then by their saved random order.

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
