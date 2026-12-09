# Corporate identity and private participation

Proposed for review in PR #33. This records the target and its acceptance criteria. The architecture plan describes the running version.

## What we protect

A member should be able to vote and send kudos without giving a team administrator the ability to impersonate them. The recipient of kudos is public after reveal. The sender and individual ballots are private. The stronger requirement is that a production operator with access to the application, its database, backups and request telemetry cannot reconstruct who sent what.

Today an administrator can issue a member login link. The web server receives an identified session and a choice in the same request. During an open round, stored vote keys and entry owner tags can be recomputed with COOKIE_SECRET and the roster. Final aggregation removes live rows, but previous snapshots can survive. The current deployment only hides choices from ordinary board views. Explain this limit to participants before collecting sensitive feedback.

## Corporate sign-in and roles

Sign in with a one-time code delivered by the application's SMTP sender to an active member's pre-enrolled corporate mailbox. Bind the challenge to the requesting browser, team and member. Generate codes securely, expire them quickly, store a keyed verifier, limit requests and attempts, and consume the challenge atomically. Use generic request responses. Keep codes out of admin screens, CLI output, production logs and traces.

Each membership has one fixed address and a stable internal ID. Enforce unique membership per address within a team, including restoration workflows. Members and team admins cannot redirect login mail by editing the address. Bootstrap the first admin by enrolling an address through deployment setup; that person proves mailbox access like any other member. Team administration is an extra permission. Admins vote under the same quota as every participant. Check membership and role on protected operations.

Use revocable server-side sessions with an absolute expiry. Proposed default: eight hours from mailbox verification, without silent renewal. Expire the original login challenge and cap its resulting session relative to challenge issuance so a code received just before mailbox closure cannot extend this bound. Close open SSE streams on expiry or membership revocation. Archiving in KudoRetro revokes outstanding challenges and sessions immediately. SMTP alone supplies no employee termination event. If the mailbox is disabled and the roster entry remains active, access can persist until session expiry. Forwarded or reassigned mailboxes can still receive codes. Agree with the team that personal addresses are never reused, or archive the previous membership before reassignment and explicitly enroll the new person with a fresh ID. Mailbox access proves control of an address, not continuity of the human owner.

## Operator-resistant participation

Treat this as a separate delivery decision. Changing login leaves the operator of the current service able to observe an identified request and its contents. Splitting processes on the same VM or hashing participant IDs with another server secret leaves that operator in control.

Evaluate an independently operated collection service with an independently delivered client. The identity service authenticates eligibility and limits issuance per round. The collector accepts unlinkable credentials without corporate cookies or a member identifier. Investigate reviewed anonymous credential or blind issuance protocols. Privacy Pass describes issuance/redemption and its trust assumptions; it does not supply a voting system. No bespoke cryptography. Separate control over client updates, TLS termination, logs, backups and deployment credentials. An operator who can silently replace the client can collect choices before submission.

Before choosing a protocol, demonstrate budgets per column, one vote per item, changes and withdrawals, editing one's own kudos, duplicate and self-kudos restrictions, and behavior on loss of browser state. Test whether named completion, immediate SSE, timestamps, IPs, small groups and successive totals allow correlation. Evaluate batch submission or delayed publication and minimum group size. Document the agreed threshold, timing, anonymous credential expiry after offboarding, operator collusion assumptions and what can still be inferred from free text. If independent control and a suitable protocol are unavailable, retain the limited privacy claim or use an independently assessed external tool for sensitive rounds.

## Rollout and acceptance

1. Inventory teams, identities, active retros, privileged accounts, backups and retention. Pilot corporate login with test members. Verify account recovery and admin bootstrap. Resolve ambiguous historical identities explicitly.
2. Cut over production login. Revoke legacy cookies and outstanding login/email-change tokens. Remove roster-issued and emailed login links, local admin password/reset, local email editing and their routes, CLI commands and templates. Replace demo and browser-test login with isolated test identities. Verify old URLs, sessions and fallback paths cannot authenticate, including after a rollback. Test mailbox closure, local archival and existing browser sessions against the distinct expiry rules above. An admin can participate exactly once and cannot act as another member.
3. Prototype the private round with synthetic data. Review a complete deployment including client delivery, edge logs, traces, SQLite journals, exports and backup restoration from each operator's perspective. Require independent security review and a documented threat model before making the stronger claim.
4. Introduce a versioned privacy mode for new rounds only. Finish older rounds under their original terms. Apply a documented retention window to legacy backups and test restore handling. Published aggregates remain historical. Existing rounds cannot acquire stronger anonymity retroactively.

References: [RFC 9576, deployment models and privacy considerations](https://www.rfc-editor.org/rfc/rfc9576.html).
