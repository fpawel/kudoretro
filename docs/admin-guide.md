# Administrator guide

Administrators manage the team roster and retrospective settings. They cannot view or set another member's password.

If a member has lost access to their old email address and also forgotten their password, they cannot confirm a new address from the profile or recover the account. Archive the old membership, then add the person again with their new email address. The new membership uses a new account and must be activated. The archived membership remains in the team's history.

You can import members and their job titles from a tab-separated file with the `name`, `email`, and `job_title` columns by running `kudoretro member import --team "Team Name" --file roster.tsv`. New accounts that need activation receive an activation email. Existing members are not added again or emailed; a non-empty job title in the file updates their current title. The command can be run again safely.
