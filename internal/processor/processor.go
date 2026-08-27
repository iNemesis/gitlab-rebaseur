package processor

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	internalgitlab "github.com/inemesis/gitlab-rebaseur/internal/gitlab"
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
	return status != "canceled" && !strings.Contains(mr.Description, "| major |")
}

// waitForPipeline polls until the latest MR pipeline reaches a terminal state.
// notBefore skips pipelines that predate the rebase (compares CreatedAt).
// The first check is immediate; subsequent checks wait pipelinePollInterval.
func (p *Processor) waitForPipeline(ctx context.Context, project string, mrIID int64, notBefore time.Time) error {
	deadline := time.Now().Add(60 * time.Minute)
	for time.Now().Before(deadline) {
		// Check first, then sleep — avoids waiting a full interval when the
		// pipeline is already in a terminal state at call time.
		pipeline, err := p.client.GetLatestMRPipeline(ctx, project, mrIID)
		if err != nil {
			return fmt.Errorf("getting pipeline: %w", err)
		}
		if pipeline == nil {
			p.logger.Info("no pipeline found yet, waiting...", "mr_iid", mrIID)
		} else if pipeline.CreatedAt.Before(notBefore) {
			p.logger.Info("pipeline predates rebase, waiting for new pipeline...", "mr_iid", mrIID, "pipeline_id", pipeline.ID)
		} else {
			switch pipeline.Status {
			case "success":
				return nil
			case "failed", "canceled":
				return fmt.Errorf("pipeline %d %s", pipeline.ID, pipeline.Status)
			default:
				p.logger.Info("pipeline in progress, waiting...", "mr_iid", mrIID, "pipeline_id", pipeline.ID, "status", pipeline.Status)
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.pipelinePollInterval):
		}
	}
	return fmt.Errorf("pipeline wait timed out after 60 minutes")
}

// processMR runs the rebase → wait-for-pipeline → merge sequence for a single MR,
// or retry-pipeline → wait-for-pipeline → merge if no rebase is needed.
func (p *Processor) processMR(ctx context.Context, project string, mr internalgitlab.MergeRequest) MRResult {
	result := MRResult{IID: mr.IID, Title: mr.Title}

	var notBefore time.Time

	if mr.NeedsRebase {
		p.logger.Info("rebasing...", "mr_iid", mr.IID)
		notBefore = time.Now()
		if err := p.client.RebaseMR(ctx, project, mr.IID); err != nil {
			result.Error = fmt.Sprintf("rebase: %v", err)
			p.logger.Error("rebase failed", "mr_iid", mr.IID, "error", err)
			return result
		}
		p.logger.Info("rebase OK, waiting for pipeline...", "mr_iid", mr.IID)
	} else {
		p.logger.Info("branch up-to-date, retrying failed pipeline jobs...", "mr_iid", mr.IID, "pipeline_id", mr.HeadPipelineID)
		if err := p.client.RetryPipeline(ctx, project, mr.HeadPipelineID); err != nil {
			result.Error = fmt.Sprintf("retry pipeline: %v", err)
			p.logger.Error("pipeline retry failed", "mr_iid", mr.IID, "error", err)
			return result
		}
		// notBefore stays zero: the retried pipeline keeps its original CreatedAt,
		// so we must not filter by date.
		p.logger.Info("pipeline retried, waiting for pipeline...", "mr_iid", mr.IID)
	}

	if err := p.waitForPipeline(ctx, project, mr.IID, notBefore); err != nil {
		result.Error = fmt.Sprintf("pipeline: %v", err)
		p.logger.Error("pipeline error", "mr_iid", mr.IID, "error", err)
		return result
	}
	p.logger.Info("pipeline passed, merging...", "mr_iid", mr.IID)

	if err := p.client.MergeMR(ctx, project, mr.IID); err != nil {
		result.Error = fmt.Sprintf("merge: %v", err)
		p.logger.Error("merge failed", "mr_iid", mr.IID, "error", err)
		return result
	}

	p.logger.Info("merged successfully", "mr_iid", mr.IID)
	result.Success = true
	return result
}

// Run fetches open MRs for the given project/author, filters, and processes each one.
func (p *Processor) Run(ctx context.Context, project, author string) error {
	p.logger.Info("fetching open MRs...", "project", project, "author", author)

	mrs, err := p.client.ListOpenMRsByAuthor(ctx, project, author)
	if err != nil {
		return fmt.Errorf("listing MRs: %w", err)
	}

	p.logger.Info("founded MRs before filtering", "count", len(mrs))

	var toProcess []internalgitlab.MergeRequest
	for _, mr := range mrs {
		if shouldProcess(mr) {
			toProcess = append(toProcess, mr)
		}
	}

	p.logger.Info("MRs to process after filtering", "count", len(toProcess))

	if len(toProcess) == 0 {
		p.logger.Info("no MRs to process")
		return nil
	}

	var results []MRResult
	for _, mr := range toProcess {
		res := p.processMR(ctx, project, mr)
		results = append(results, res)
	}

	printSummary(p.logger, results)
	return nil
}

// printSummary logs a human-readable summary of all MR processing results.
func printSummary(logger *slog.Logger, results []MRResult) {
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
		logger.Info("summary: merged", "count", len(merged), "iids", strings.Join(iids, ", "))
	} else {
		logger.Info("summary: merged", "count", 0)
	}

	if len(failed) > 0 {
		for _, r := range failed {
			logger.Error("summary: failed", "mr_iid", r.IID, "reason", r.Error)
		}
	} else {
		logger.Info("summary: failed", "count", 0)
	}
}
