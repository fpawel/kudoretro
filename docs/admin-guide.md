# Administrator guide

Administrators manage the team roster and retrospective settings. They cannot view or set another member's password.

If a member has lost access to their old email address and also forgotten their password, they cannot confirm a new address from the profile or recover the account. Archive the old membership, then add the person again with their new email address. The new membership uses a new account and must be activated. The archived membership remains in the team's history.

You can import members and their job titles from a tab-separated file with the `name`, `email`, and `job_title` columns by running `kudoretro member import --team "Team Name" --file roster.tsv`. New accounts that need activation receive an activation email. Existing members are not added again or emailed; a non-empty job title in the file updates their current title. The command can be run again safely.

On the team page, an administrator can enable Confluence mentions. When enabled, the part of each member's email before `@` is used as the Confluence username if it matches the supported username format. Otherwise, or when the setting is off, the export uses the member's display name. The export can be copied from the results tab by choosing Markdown or Confluence under Export.

For example, the exported action item looks like `# ☐ Publish the test notes (Owner: [~casey])`. In Confluence, choose Insert > Markup or press Ctrl+Shift+D, paste the copied text, review the preview, and insert it. In Jira, paste it into a description or comment field that accepts wiki markup.
