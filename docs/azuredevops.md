# Azure DevOps pull requests

Back to the [README](../README.md).

Plumbix is bringing the gate it has on GitHub pull requests ([github.md](github.md)) to Azure DevOps. This page says what works today and what does not yet; the design of the whole is in [work_units/WU-085.md](../work_units/WU-085.md).

## What works today (WU-085)

1. **Register the repository with pull requests on**: `plumbix repo add --host azuredevops --url https://dev.azure.com/<org>/<project>/_git/<repo> --pull-requests`, or `plumbix repo set <id> --pull-requests` for a registered one. The merger is `azuredevops` and nothing else: Plumbix does not merge on Azure DevOps.
2. **Every change is a pull request.** On such a repository `plumbix submit` and `submit_change` are refused with `pull_request_required`. Open a pull request on Azure DevOps; the poller takes it at its next pass. There is no webhook.
3. **Intake.** An active pull request becomes a change: its branches, its title, its description as the intent, its author's sign-in name as `submitted_by`. Criteria come from the list under an `Acceptance criteria` heading in the description, or from a line `Acceptance criteria: cs_<id>` naming a criteria set, as on GitHub. Drafts are taken too. Pull requests from forks are skipped.
4. **Following it.** An edited title or description updates the change. An abandoned pull request closes it. A completed one is recorded as Azure DevOps' merge, with who completed it.

A description on Azure DevOps holds 4,000 characters, intent and criteria together. Name a criteria set when the list is long.

The token is the one Plumbix already uses for the repository (`PLUMBIX_AZURE_DEVOPS_TOKEN`, or the repository's own): Code, read and write.

## What does not work yet

- **Verdicts are not published on the pull request** (WU-086). The run and its verdict are in Plumbix only; the server log says so once per repository.
- **Nothing is held** (WU-087). No status exists for a branch policy to require, an approving vote is not read, and a completion that overrode policies is not told apart from any other.
- **No report** on the repository card or in the CLI (WU-088).

Until WU-087, a pull request completed while its change was not approved still raises a `gate_bypassed` alert.
