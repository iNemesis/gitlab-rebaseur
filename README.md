# gitlab-rebaseur

Rebase and merge open GitLab MRs from a bot user (e.g. Renovate), sequentially.

## Usage

```bash
GITLAB_TOKEN=<your-token> gitlab-rebaseur \
  --gitlab-url https://gitlab.example.com \
  --project mygroup/myrepo \
  --author renovate-bot
```

## What it does

1. Lists open MRs authored by `--author`, excluding those with a failed/canceled pipeline
2. For each MR: rebases it, waits up to 20 minutes for CI to pass, then merges it
3. Logs progress and prints a summary of merged and failed MRs at the end

## Install

```bash
go install github.com/antoine-mazure/gitlab-rebaseur@latest
```

## Required token scopes

The `GITLAB_TOKEN` needs: `api` scope.
