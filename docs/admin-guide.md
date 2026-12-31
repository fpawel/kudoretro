# Administrator guide

Administrators manage the team roster and retrospective settings. They cannot view or set another member's password.

If a member has lost access to their old email address and also forgotten their password, they cannot confirm a new address from the profile or recover the account. Archive the old membership, then add the person again with their new email address. The new membership uses a new account and must be activated. The archived membership remains in the team's history.

You can import members, job titles, and optional Confluence usernames from a tab-separated file with the `name`, `email`, `job_title`, and optional `confluence_user` columns by running `kudoretro member import --team "Team Name" --file roster.tsv`. New accounts that need activation receive an activation email. Existing members are not added again or emailed; non-empty job titles and a supplied `confluence_user` column update their current values. Files without `confluence_user` keep the previous behavior. The command can be run again safely.

An administrator can set each member's Confluence username on that member's page. The value is optional and is checked for its allowed characters. The Confluence export uses `[~username]` when a username is set, and the member's display name otherwise. The export can be copied from the results tab by choosing Markdown or Confluence under Export.

For example, the exported action item looks like `# ☐ Publish the test notes (Owner: [~casey])`. In Confluence, choose Insert > Markup or press Ctrl+Shift+D, paste the copied text, review the preview, and insert it. In Jira, paste it into a description or comment field that accepts wiki markup.
