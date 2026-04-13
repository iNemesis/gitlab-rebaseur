# Design Spec: gitlab-rebaseur

**Date:** 2026-04-13  
**Status:** Approved

## Overview

A Go CLI tool that fetches open, non-failing Merge Requests from a GitLab project authored by a configurable user (typically a bot like Renovate), then sequentially rebases and merges each one, waiting for the CI pipeline to pass before merging.

## Usage

```bash
GITLAB_TOKEN=xxx gitlab-rebaseur \
  --gitlab-url https://gitlab.mycompany.com \
  --project mygroup/myrepo \
  --author renovate-bot
```

### Flags

| Flag | Required | Description |
|------|----------|-------------|
| `--gitlab-url` | Yes | Base URL of the GitLab instance |
| `--project` | Yes | Project path in `namespace/project` format |
| `--author` | Yes | GitLab username of the MR author to filter on |

### Environment Variables

| Variable | Description |
|----------|-------------|
| `GITLAB_TOKEN` | GitLab personal access token (required) |

## Architecture

```
gitlab-rebaseur/
├── main.go                      # entry point, delegates to cmd/
├── cmd/
│   └── root.go                  # CLI flags, bootstrap, calls processor
├── internal/
│   ├── gitlab/
│   │   └── client.go            # GitLab API wrapper (list MRs, rebase, merge, get pipelines)
│   └── processor/
│       └── processor.go         # orchestration loop: rebase → wait pipeline → merge
└── go.mod
```

### Dependencies

- `github.com/xanzy/go-gitlab` — GitLab API client for Go
- `github.com/spf13/cobra` — CLI framework (flags, help generation)
- `log/slog` (stdlib, Go 1.21+) — structured logging

## Orchestration Flow

### Step 1: List Merge Requests

Call `GET /projects/:id/merge_requests` with:
- `state=opened`
- `author_username=<author>`

Filter client-side: exclude MRs whose latest pipeline status is `failed` or `canceled`.

### Step 2: Process Each MR Sequentially

For each MR (in API order):

```
a. REBASE
   → PUT /projects/:id/merge_requests/:iid/rebase
   → Poll rebase_in_progress every 5s, timeout 2 minutes
   → On failure: log error, continue to next MR

b. WAIT FOR PIPELINE
   → After the rebase completes, identify the pipeline triggered by the rebase
     (the most recent pipeline created after the rebase API call returns)
   → Poll GET /projects/:id/merge_requests/:iid/pipelines every 30s
   → Timeout: 20 minutes
   → On pipeline failed/canceled: log error, continue to next MR

c. MERGE
   → PUT /projects/:id/merge_requests/:iid/merge
   → On failure: log error, continue to next MR
```

### Step 3: Summary

After processing all MRs, print a summary:
- List of successfully merged MRs (with IID and title)
- List of failed MRs with reason (rebase conflict / pipeline failure / merge error)

## Error Handling

- Errors are non-fatal per MR: a failure at any step logs the error with the MR IID and reason, then moves on to the next MR.
- Fatal errors (missing token, invalid project path, authentication failure) cause immediate exit with a clear message.
- Rebase polling timeout (2 min) and pipeline polling timeout (20 min) are treated as errors.

## Output Format

Real-time progress on stdout:

```
[MR !42] rebasing...
[MR !42] rebase OK, waiting for pipeline...
[MR !42] pipeline passed, merging...
[MR !42] merged successfully
[MR !57] rebase failed: conflict detected
[MR !61] rebasing...
...

=== Summary ===
Merged (2): !42, !61
Failed (1): !57 (rebase: conflict detected)
```

## Filtering Logic

A MR is included for processing if ALL of the following are true:
1. `state == "opened"`
2. `author.username == <author flag value>`
3. Latest pipeline status is NOT `failed` or `canceled` (or no pipeline exists)

## Testing Strategy

- Unit tests for the processor logic using a mock GitLab client interface
- Integration test (optional, with a real GitLab token) guarded by a build tag
