# gitlab-rebaseur Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a Go CLI that fetches open Renovate MRs from GitLab, then sequentially rebases and merges each one after its CI pipeline passes.

**Architecture:** Cobra CLI in `cmd/root.go` bootstraps and delegates to a `processor.Processor` that orchestrates the rebase→wait→merge loop. The processor depends on a `gitlab.Client` interface, making it fully testable without real API calls.

**Tech Stack:** Go 1.21+, `github.com/spf13/cobra`, `github.com/xanzy/go-gitlab`, `log/slog` (stdlib)

---

## File Map

| File | Responsibility |
|------|---------------|
| `main.go` | Entry point — calls `cmd.Execute()` |
| `cmd/root.go` | CLI flags (`--gitlab-url`, `--project`, `--author`), reads `GITLAB_TOKEN`, builds dependencies, calls processor |
| `internal/gitlab/client.go` | `Client` interface + `gitlabClient` concrete implementation wrapping `xanzy/go-gitlab` |
| `internal/gitlab/client_test.go` | (optional) smoke tests for client construction |
| `internal/processor/processor.go` | `Processor` struct: list → filter → rebase → wait pipeline → merge → summary |
| `internal/processor/processor_test.go` | Unit tests using mock `gitlab.Client` |
| `go.mod` / `go.sum` | Module definition |

---

## Task 1: Initialize Go module and dependencies

**Files:**
- Create: `go.mod`
- Create: `main.go`

- [ ] **Step 1: Init Go module**

> **Note:** Replace `yourusername` with your actual GitHub username or organization throughout the plan. All import paths reference this module name — pick it now and be consistent.

```bash
go mod init github.com/yourusername/gitlab-rebaseur
```

Expected: `go.mod` created with `module github.com/yourusername/gitlab-rebaseur` and `go 1.21` (or current version).

- [ ] **Step 2: Add dependencies**

```bash
go get github.com/spf13/cobra@latest
go get github.com/xanzy/go-gitlab@latest
```

Expected: `go.mod` and `go.sum` updated with both deps.

- [ ] **Step 3: Write `main.go`**

```go
package main

import "github.com/yourusername/gitlab-rebaseur/cmd"

func main() {
	cmd.Execute()
}
```

- [ ] **Step 4: Verify it compiles (will fail until cmd/ exists — skip for now)**

We'll verify at the end of Task 2.

---

## Task 2: CLI entry point (`cmd/root.go`)

**Files:**
- Create: `cmd/root.go`

- [ ] **Step 1: Create `cmd/root.go` with Cobra root command**

```go
package cmd

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
	internalgitlab "github.com/yourusername/gitlab-rebaseur/internal/gitlab"
	"github.com/yourusername/gitlab-rebaseur/internal/processor"
)

var (
	gitlabURL string
	project   string
	author    string
)

var rootCmd = &cobra.Command{
	Use:   "gitlab-rebaseur",
	Short: "Rebase and merge open Renovate MRs on GitLab",
	RunE:  run,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func init() {
	rootCmd.Flags().StringVar(&gitlabURL, "gitlab-url", "", "GitLab instance base URL (required)")
	rootCmd.Flags().StringVar(&project, "project", "", "Project path as namespace/project (required)")
	rootCmd.Flags().StringVar(&author, "author", "", "GitLab username of MR author to process (required)")

	_ = rootCmd.MarkFlagRequired("gitlab-url")
	_ = rootCmd.MarkFlagRequired("project")
	_ = rootCmd.MarkFlagRequired("author")
}

func run(cmd *cobra.Command, args []string) error {
	token := os.Getenv("GITLAB_TOKEN")
	if token == "" {
		return fmt.Errorf("GITLAB_TOKEN environment variable is required")
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	client, err := internalgitlab.NewClient(gitlabURL, token)
	if err != nil {
		return fmt.Errorf("failed to create GitLab client: %w", err)
	}

	proc := processor.New(client, logger)
	return proc.Run(cmd.Context(), project, author)
}
```

- [ ] **Step 2: Verify the project compiles (stubs for internal packages don't exist yet — expected to fail)**

```bash
go build ./...
```

Expected: compile errors about missing packages. That's fine — we're building incrementally.

---

## Task 3: GitLab client interface and implementation (`internal/gitlab/client.go`)

**Files:**
- Create: `internal/gitlab/client.go`

- [ ] **Step 1: Write the interface and structs**

```go
package gitlab

import (
	"context"
	"fmt"
	"time"

	gogitlab "github.com/xanzy/go-gitlab"
)

// MergeRequest is our internal representation of a GitLab MR.
type MergeRequest struct {
	IID            int
	Title          string
	HeadPipelineID int    // 0 if no pipeline
	PipelineStatus string // "" if no pipeline
}

// Pipeline is our internal representation of a GitLab pipeline.
type Pipeline struct {
	ID        int
	Status    string
	CreatedAt time.Time
}

// Client abstracts GitLab API calls needed by the processor.
type Client interface {
	// ListOpenMRsByAuthor returns open MRs for the project authored by authorUsername.
	ListOpenMRsByAuthor(ctx context.Context, project, authorUsername string) ([]MergeRequest, error)

	// RebaseMR triggers a rebase on the MR and polls until complete or timeout.
	// Returns an error if the rebase failed or timed out.
	RebaseMR(ctx context.Context, project string, mrIID int) error

	// GetLatestMRPipeline returns the most recent pipeline for the MR.
	// Returns nil, nil if no pipeline exists.
	GetLatestMRPipeline(ctx context.Context, project string, mrIID int) (*Pipeline, error)

	// MergeMR merges the MR.
	MergeMR(ctx context.Context, project string, mrIID int) error
}

// gitlabClient is the real implementation backed by xanzy/go-gitlab.
type gitlabClient struct {
	gl *gogitlab.Client
}

// NewClient constructs a gitlabClient pointed at baseURL authenticated with token.
func NewClient(baseURL, token string) (Client, error) {
	gl, err := gogitlab.NewClient(token, gogitlab.WithBaseURL(baseURL))
	if err != nil {
		return nil, fmt.Errorf("creating go-gitlab client: %w", err)
	}
	return &gitlabClient{gl: gl}, nil
}
```

- [ ] **Step 2: Implement `ListOpenMRsByAuthor`**

```go
func (c *gitlabClient) ListOpenMRsByAuthor(ctx context.Context, project, authorUsername string) ([]MergeRequest, error) {
	opts := &gogitlab.ListProjectMergeRequestsOptions{
		State:          gogitlab.Ptr("opened"),
		AuthorUsername: gogitlab.Ptr(authorUsername),
		ListOptions:    gogitlab.ListOptions{PerPage: 100},
	}

	var result []MergeRequest
	for {
		mrs, resp, err := c.gl.MergeRequests.ListProjectMergeRequests(project, opts, gogitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("listing MRs: %w", err)
		}
		for _, mr := range mrs {
			m := MergeRequest{
				IID:   mr.IID,
				Title: mr.Title,
			}
			if mr.HeadPipeline != nil {
				m.HeadPipelineID = mr.HeadPipeline.ID
				m.PipelineStatus = string(mr.HeadPipeline.Status)
			}
			result = append(result, m)
		}
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return result, nil
}
```

- [ ] **Step 3: Implement `RebaseMR`**

Poll `rebase_in_progress` every 5s, timeout 2 minutes.

```go
func (c *gitlabClient) RebaseMR(ctx context.Context, project string, mrIID int) error {
	_, _, err := c.gl.MergeRequests.RebaseMergeRequest(project, mrIID, nil, gogitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("triggering rebase: %w", err)
	}

	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}

		mr, _, err := c.gl.MergeRequests.GetMergeRequest(project, mrIID, nil, gogitlab.WithContext(ctx))
		if err != nil {
			return fmt.Errorf("polling rebase status: %w", err)
		}
		if mr.MergeError != "" {
			return fmt.Errorf("rebase failed: %s", mr.MergeError)
		}
		if !mr.RebaseInProgress {
			return nil
		}
	}
	return fmt.Errorf("rebase timed out after 2 minutes")
}
```

- [ ] **Step 4: Implement `GetLatestMRPipeline`**

```go
func (c *gitlabClient) GetLatestMRPipeline(ctx context.Context, project string, mrIID int) (*Pipeline, error) {
	opts := &gogitlab.ListMergeRequestPipelinesOptions{}
	pipelines, _, err := c.gl.MergeRequests.ListMergeRequestPipelines(project, mrIID, opts, gogitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("listing MR pipelines: %w", err)
	}
	if len(pipelines) == 0 {
		return nil, nil
	}
	// Pipelines are returned most-recent first.
	p := pipelines[0]
	return &Pipeline{
		ID:        p.ID,
		Status:    string(p.Status),
		CreatedAt: *p.CreatedAt,
	}, nil
}
```

- [ ] **Step 5: Implement `MergeMR`**

```go
func (c *gitlabClient) MergeMR(ctx context.Context, project string, mrIID int) error {
	_, _, err := c.gl.MergeRequests.AcceptMergeRequest(project, mrIID, nil, gogitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("merging MR: %w", err)
	}
	return nil
}
```

- [ ] **Step 6: Verify compilation**

```bash
go build ./...
```

Expected: no errors (cmd/root.go still needs processor, next task).

---

## Task 4: Processor — orchestration logic (`internal/processor/processor.go`)

**Files:**
- Create: `internal/processor/processor.go`

- [ ] **Step 1: Write `Processor` struct and constructor**

```go
package processor

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	internalgitlab "github.com/yourusername/gitlab-rebaseur/internal/gitlab"
)

// MRResult tracks the outcome of processing a single MR.
type MRResult struct {
	IID     int
	Title   string
	Success bool
	Error   string // non-empty on failure
}

// Processor orchestrates the rebase → wait pipeline → merge loop.
type Processor struct {
	client internalgitlab.Client
	logger *slog.Logger
}

// New creates a Processor.
func New(client internalgitlab.Client, logger *slog.Logger) *Processor {
	return &Processor{client: client, logger: logger}
}
```

- [ ] **Step 2: Implement filtering**

```go
// shouldProcess returns true if the MR should be rebased and merged.
// Excludes MRs whose latest pipeline is failed or canceled.
func shouldProcess(mr internalgitlab.MergeRequest) bool {
	status := mr.PipelineStatus
	return status != "failed" && status != "canceled"
}
```

- [ ] **Step 3: Implement `waitForPipeline`**

Polls the latest MR pipeline every 30s, up to 20 minutes. The pipeline to watch is identified as the most recent one after the rebase completes (we record the time before calling rebase and compare).

```go
const (
	pipelinePollInterval = 30 * time.Second
	pipelineTimeout      = 20 * time.Minute
)

// waitForPipeline polls until the latest MR pipeline reaches a terminal state.
// notBefore is used to skip pipelines that predate the rebase (by createdAt).
func (p *Processor) waitForPipeline(ctx context.Context, project string, mrIID int, notBefore time.Time) error {
	deadline := time.Now().Add(pipelineTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pipelinePollInterval):
		}

		pipeline, err := p.client.GetLatestMRPipeline(ctx, project, mrIID)
		if err != nil {
			return fmt.Errorf("getting pipeline: %w", err)
		}
		if pipeline == nil {
			continue // no pipeline yet
		}
		if pipeline.CreatedAt.Before(notBefore) {
			continue // this pipeline predates the rebase
		}

		switch pipeline.Status {
		case "success":
			return nil
		case "failed", "canceled":
			return fmt.Errorf("pipeline %d %s", pipeline.ID, pipeline.Status)
		default:
			p.logger.Info(fmt.Sprintf("[MR !%d] pipeline %d status: %s, waiting...", mrIID, pipeline.ID, pipeline.Status))
		}
	}
	return fmt.Errorf("pipeline wait timed out after 20 minutes")
}
```

- [ ] **Step 4: Implement `processMR`**

```go
func (p *Processor) processMR(ctx context.Context, project string, mr internalgitlab.MergeRequest) MRResult {
	result := MRResult{IID: mr.IID, Title: mr.Title}

	// Rebase
	p.logger.Info(fmt.Sprintf("[MR !%d] rebasing...", mr.IID))
	rebaseStart := time.Now()
	if err := p.client.RebaseMR(ctx, project, mr.IID); err != nil {
		result.Error = fmt.Sprintf("rebase: %s", err)
		p.logger.Error(fmt.Sprintf("[MR !%d] rebase failed: %s", mr.IID, err))
		return result
	}
	p.logger.Info(fmt.Sprintf("[MR !%d] rebase OK, waiting for pipeline...", mr.IID))

	// Wait for pipeline
	if err := p.waitForPipeline(ctx, project, mr.IID, rebaseStart); err != nil {
		result.Error = fmt.Sprintf("pipeline: %s", err)
		p.logger.Error(fmt.Sprintf("[MR !%d] pipeline error: %s", mr.IID, err))
		return result
	}
	p.logger.Info(fmt.Sprintf("[MR !%d] pipeline passed, merging...", mr.IID))

	// Merge
	if err := p.client.MergeMR(ctx, project, mr.IID); err != nil {
		result.Error = fmt.Sprintf("merge: %s", err)
		p.logger.Error(fmt.Sprintf("[MR !%d] merge failed: %s", mr.IID, err))
		return result
	}

	p.logger.Info(fmt.Sprintf("[MR !%d] merged successfully", mr.IID))
	result.Success = true
	return result
}
```

- [ ] **Step 5: Implement `Run`**

```go
// Run is the main entry point: list, filter, process, summarize.
func (p *Processor) Run(ctx context.Context, project, author string) error {
	p.logger.Info(fmt.Sprintf("Fetching open MRs for project %s authored by %s...", project, author))

	mrs, err := p.client.ListOpenMRsByAuthor(ctx, project, author)
	if err != nil {
		return fmt.Errorf("listing MRs: %w", err)
	}

	// Filter
	var toProcess []internalgitlab.MergeRequest
	for _, mr := range mrs {
		if shouldProcess(mr) {
			toProcess = append(toProcess, mr)
		}
	}

	p.logger.Info(fmt.Sprintf("Found %d MR(s) to process (after filtering)", len(toProcess)))

	if len(toProcess) == 0 {
		fmt.Println("\nNo MRs to process.")
		return nil
	}

	// Process
	var results []MRResult
	for _, mr := range toProcess {
		res := p.processMR(ctx, project, mr)
		results = append(results, res)
	}

	// Summary
	printSummary(results)
	return nil
}
```

- [ ] **Step 6: Implement `printSummary`**

```go
func printSummary(results []MRResult) {
	fmt.Println("\n=== Summary ===")

	var merged, failed []MRResult
	for _, r := range results {
		if r.Success {
			merged = append(merged, r)
		} else {
			failed = append(failed, r)
		}
	}

	if len(merged) > 0 {
		iids := make([]string, len(merged))
		for i, r := range merged {
			iids[i] = fmt.Sprintf("!%d", r.IID)
		}
		fmt.Printf("Merged (%d): %s\n", len(merged), strings.Join(iids, ", "))
	} else {
		fmt.Println("Merged (0): none")
	}

	if len(failed) > 0 {
		fmt.Printf("Failed (%d):\n", len(failed))
		for _, r := range failed {
			fmt.Printf("  !%d: %s\n", r.IID, r.Error)
		}
	} else {
		fmt.Println("Failed (0): none")
	}
}
```

- [ ] **Step 7: Verify full compilation**

```bash
go build ./...
```

Expected: successful build, binary produced.

- [ ] **Step 8: Commit**

```bash
git init
git add .
git commit -m "feat: initial implementation of gitlab-rebaseur"
```

---

## Task 5: Unit tests for the processor (`internal/processor/processor_test.go`)

**Files:**
- Create: `internal/processor/processor_test.go`

The processor depends on the `gitlab.Client` interface — we mock it for tests. No real GitLab calls needed.

- [ ] **Step 1: Write the mock client**

```go
package processor_test

import (
	"context"
	"testing"
	"time"

	internalgitlab "github.com/yourusername/gitlab-rebaseur/internal/gitlab"
	"github.com/yourusername/gitlab-rebaseur/internal/processor"
	"log/slog"
	"os"
)

// mockClient implements gitlab.Client for testing.
type mockClient struct {
	mrs             []internalgitlab.MergeRequest
	rebaseErr       map[int]error   // mrIID → error (nil = success)
	pipelineResults map[int]*internalgitlab.Pipeline
	mergeErr        map[int]error
	pipelineCallCount map[int]int
}

func (m *mockClient) ListOpenMRsByAuthor(_ context.Context, _, _ string) ([]internalgitlab.MergeRequest, error) {
	return m.mrs, nil
}

func (m *mockClient) RebaseMR(_ context.Context, _ string, mrIID int) error {
	if m.rebaseErr != nil {
		if err, ok := m.rebaseErr[mrIID]; ok {
			return err
		}
	}
	return nil
}

func (m *mockClient) GetLatestMRPipeline(_ context.Context, _ string, mrIID int) (*internalgitlab.Pipeline, error) {
	if m.pipelineCallCount == nil {
		m.pipelineCallCount = make(map[int]int)
	}
	m.pipelineCallCount[mrIID]++
	if p, ok := m.pipelineResults[mrIID]; ok {
		return p, nil
	}
	return nil, nil
}

func (m *mockClient) MergeMR(_ context.Context, _ string, mrIID int) error {
	if m.mergeErr != nil {
		if err, ok := m.mergeErr[mrIID]; ok {
			return err
		}
	}
	return nil
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
}
```

- [ ] **Step 2: Write failing test — happy path (rebase + pipeline pass + merge)**

```go
func TestRun_HappyPath(t *testing.T) {
	now := time.Now()
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 42, Title: "Update dep", PipelineStatus: "success"},
		},
		pipelineResults: map[int]*internalgitlab.Pipeline{
			42: {ID: 100, Status: "success", CreatedAt: now.Add(1 * time.Second)},
		},
	}

	proc := processor.New(client, newTestLogger())
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}
```

- [ ] **Step 3: Run the test — it will hang for 30s then pass (pipeline poll interval not yet shortened)**

```bash
go test ./internal/processor/ -v -run TestRun_HappyPath -timeout 60s
```

Expected: PASS, but slow (~30s wait on the first pipeline poll tick). We fix this in Step 7.

- [ ] **Step 4: Add test for MR filtered out due to failed pipeline**

Track merge calls explicitly with a boolean flag in the mock.

```go
func TestRun_FilteredOutFailedPipeline(t *testing.T) {
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 57, Title: "Update dep", PipelineStatus: "failed"},
		},
	}

	proc := processor.New(client, newTestLogger())
	proc.SetPipelinePollInterval(100 * time.Millisecond)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	// MR was filtered out — MergeMR should never have been called
	if client.mergeCalled[57] {
		t.Fatal("MergeMR should not have been called for filtered MR !57")
	}
}
```

Add `mergeCalled map[int]bool` to `mockClient` and set `m.mergeCalled[mrIID] = true` at the top of `MergeMR`:

```go
type mockClient struct {
	mrs               []internalgitlab.MergeRequest
	rebaseErr         map[int]error
	pipelineResults   map[int]*internalgitlab.Pipeline
	mergeErr          map[int]error
	mergeCalled       map[int]bool
	pipelineCallCount map[int]int
}

func (m *mockClient) MergeMR(_ context.Context, _ string, mrIID int) error {
	if m.mergeCalled == nil {
		m.mergeCalled = make(map[int]bool)
	}
	m.mergeCalled[mrIID] = true
	if m.mergeErr != nil {
		if err, ok := m.mergeErr[mrIID]; ok {
			return err
		}
	}
	return nil
}
```

- [ ] **Step 5: Add test for rebase failure — continue to next MR**

```go
func TestRun_RebaseFailure_ContinuesToNextMR(t *testing.T) {
	now := time.Now()
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 10, Title: "Fails rebase"},
			{IID: 11, Title: "Succeeds"},
		},
		rebaseErr: map[int]error{
			10: fmt.Errorf("conflict detected"),
		},
		pipelineResults: map[int]*internalgitlab.Pipeline{
			11: {ID: 200, Status: "success", CreatedAt: now.Add(1 * time.Second)},
		},
	}

	// Add import "fmt" at top of test file

	proc := processor.New(client, newTestLogger())
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}
```

- [ ] **Step 6: Add test for pipeline failure**

```go
func TestRun_PipelineFailure(t *testing.T) {
	now := time.Now()
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 20, Title: "Pipeline fails"},
		},
		pipelineResults: map[int]*internalgitlab.Pipeline{
			20: {ID: 300, Status: "failed", CreatedAt: now.Add(1 * time.Second)},
		},
	}

	proc := processor.New(client, newTestLogger())
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	// Verify MergeMR was NOT called for !20 (no merge error registered)
}
```

> **Note on test speed:** The `waitForPipeline` function uses `time.After(30s)` — in tests, the mock returns a terminal status immediately, so the pipeline poll loop returns on the first tick. Tests will wait up to 30s unless you inject a shorter poll interval. To avoid slow tests, add an optional `pipelinePollInterval` field to `Processor` (defaulting to 30s) and set it to 100ms in tests.

- [ ] **Step 7: Make `pipelinePollInterval` injectable for fast tests**

In `internal/processor/processor.go`, change:

```go
type Processor struct {
	client               internalgitlab.Client
	logger               *slog.Logger
	pipelinePollInterval time.Duration // defaults to 30s
}

func New(client internalgitlab.Client, logger *slog.Logger) *Processor {
	return &Processor{
		client:               client,
		logger:               logger,
		pipelinePollInterval: 30 * time.Second,
	}
}
```

And in tests, add after `processor.New(...)`:
```go
proc.SetPipelinePollInterval(100 * time.Millisecond)
```

Add to processor.go:
```go
func (p *Processor) SetPipelinePollInterval(d time.Duration) {
	p.pipelinePollInterval = d
}
```

Update `waitForPipeline` to use `p.pipelinePollInterval` instead of the constant.

- [ ] **Step 8: Run all tests**

```bash
go test ./... -v
```

Expected: all tests PASS.

- [ ] **Step 9: Commit**

```bash
git add .
git commit -m "test: add unit tests for processor"
```

---

## Task 6: Final verification and README

**Files:**
- Create: `README.md`

- [ ] **Step 1: Run full build and tests**

```bash
go build ./... && go test ./...
```

Expected: all pass.

- [ ] **Step 2: Run the binary with --help to verify flags**

```bash
go run . --help
```

Expected output:
```
Rebase and merge open Renovate MRs on GitLab

Usage:
  gitlab-rebaseur [flags]

Flags:
      --author string       GitLab username of MR author to process (required)
      --gitlab-url string   GitLab instance base URL (required)
  -h, --help                help for gitlab-rebaseur
      --project string      Project path as namespace/project (required)
```

- [ ] **Step 3: Write README**

```markdown
# gitlab-rebaseur

Rebase and merge open GitLab MRs from a bot user (e.g. Renovate), sequentially.

## Usage

\`\`\`bash
GITLAB_TOKEN=<your-token> gitlab-rebaseur \
  --gitlab-url https://gitlab.example.com \
  --project mygroup/myrepo \
  --author renovate-bot
\`\`\`

## What it does

1. Lists open MRs authored by `--author`, excluding those with a failed/canceled pipeline
2. For each MR: rebases it, waits up to 20 minutes for CI to pass, then merges it
3. Prints a summary of merged and failed MRs

## Install

\`\`\`bash
go install github.com/yourusername/gitlab-rebaseur@latest
\`\`\`

## Required token scopes

The `GITLAB_TOKEN` needs: `api` scope.
```

- [ ] **Step 4: Final commit**

```bash
git add README.md
git commit -m "docs: add README"
```
