package processor

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	internalgitlab "github.com/antoine-mazure/gitlab-rebaseur/internal/gitlab"
)

// Processor orchestrates the rebase-and-merge workflow for GitLab MRs.
type Processor struct {
	client               internalgitlab.Client
	logger               *slog.Logger
	pipelinePollInterval time.Duration // defaults to 30s, injectable for tests
}

// New creates a new Processor.
func New(client internalgitlab.Client, logger *slog.Logger) *Processor {
	return &Processor{
		client:               client,
		logger:               logger,
		pipelinePollInterval: 30 * time.Second,
	}
}

// SetPipelinePollInterval overrides the default polling interval (useful in tests).
func (p *Processor) SetPipelinePollInterval(d time.Duration) {
	p.pipelinePollInterval = d
}

// MRResult holds the outcome of processing a single MR.
type MRResult struct {
	IID     int64
	Title   string
	Success bool
	Error   string // non-empty on failure
}

// shouldProcess returns true if the MR should be processed.
// Excludes MRs whose latest pipeline is failed or canceled.
func shouldProcess(mr internalgitlab.MergeRequest) bool {
	status := mr.PipelineStatus
	return status != "failed" && status != "canceled"
}

// waitForPipeline polls until the latest MR pipeline reaches a terminal state.
// notBefore skips pipelines that predate the rebase (compares CreatedAt).
func (p *Processor) waitForPipeline(ctx context.Context, project string, mrIID int64, notBefore time.Time) error {
	deadline := time.Now().Add(20 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.pipelinePollInterval):
		}

		pipeline, err := p.client.GetLatestMRPipeline(ctx, project, mrIID)
		if err != nil {
			return fmt.Errorf("getting pipeline: %w", err)
		}
		if pipeline == nil {
			continue
		}
		if pipeline.CreatedAt.Before(notBefore) {
			continue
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

// processMR runs the rebase → wait-for-pipeline → merge sequence for a single MR.
func (p *Processor) processMR(ctx context.Context, project string, mr internalgitlab.MergeRequest) MRResult {
	result := MRResult{IID: mr.IID, Title: mr.Title}

	p.logger.Info(fmt.Sprintf("[MR !%d] rebasing...", mr.IID))
	rebaseStart := time.Now()
	if err := p.client.RebaseMR(ctx, project, mr.IID); err != nil {
		result.Error = fmt.Sprintf("rebase: %s", err)
		p.logger.Error(fmt.Sprintf("[MR !%d] rebase failed: %s", mr.IID, err))
		return result
	}
	p.logger.Info(fmt.Sprintf("[MR !%d] rebase OK, waiting for pipeline...", mr.IID))

	if err := p.waitForPipeline(ctx, project, mr.IID, rebaseStart); err != nil {
		result.Error = fmt.Sprintf("pipeline: %s", err)
		p.logger.Error(fmt.Sprintf("[MR !%d] pipeline error: %s", mr.IID, err))
		return result
	}
	p.logger.Info(fmt.Sprintf("[MR !%d] pipeline passed, merging...", mr.IID))

	if err := p.client.MergeMR(ctx, project, mr.IID); err != nil {
		result.Error = fmt.Sprintf("merge: %s", err)
		p.logger.Error(fmt.Sprintf("[MR !%d] merge failed: %s", mr.IID, err))
		return result
	}

	p.logger.Info(fmt.Sprintf("[MR !%d] merged successfully", mr.IID))
	result.Success = true
	return result
}

// Run fetches open MRs for the given project/author, filters, and processes each one.
func (p *Processor) Run(ctx context.Context, project, author string) error {
	p.logger.Info(fmt.Sprintf("Fetching open MRs for project %s authored by %s...", project, author))

	mrs, err := p.client.ListOpenMRsByAuthor(ctx, project, author)
	if err != nil {
		return fmt.Errorf("listing MRs: %w", err)
	}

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

	var results []MRResult
	for _, mr := range toProcess {
		res := p.processMR(ctx, project, mr)
		results = append(results, res)
	}

	printSummary(results)
	return nil
}

// printSummary prints a human-readable summary of all MR processing results.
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
