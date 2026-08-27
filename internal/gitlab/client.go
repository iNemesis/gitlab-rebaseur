package gitlab

import (
	"context"
	"fmt"
	"time"

	gogitlab "gitlab.com/gitlab-org/api/client-go"
)

// MergeRequest is our internal representation of a GitLab MR.
type MergeRequest struct {
	IID            int64
	Title          string
	HeadPipelineID int64  // 0 if no pipeline
	PipelineStatus string // "" if no pipeline
	Description    string
	NeedsRebase    bool // true if branch has diverged from target
}

// Pipeline is our internal representation of a GitLab pipeline.
type Pipeline struct {
	ID        int64
	Status    string
	CreatedAt time.Time
}

// Client defines the interface for interacting with GitLab.
type Client interface {
	ListOpenMRsByAuthor(ctx context.Context, project, authorUsername string) ([]MergeRequest, error)
	RebaseMR(ctx context.Context, project string, mrIID int64) error
	GetLatestMRPipeline(ctx context.Context, project string, mrIID int64) (*Pipeline, error)
	MergeMR(ctx context.Context, project string, mrIID int64) error
	RetryPipeline(ctx context.Context, project string, pipelineID int64) error
}

type gitlabClient struct {
	gl *gogitlab.Client
}

// NewClient creates a new GitLab client.
func NewClient(baseURL, token string) (Client, error) {
	gl, err := gogitlab.NewClient(token, gogitlab.WithBaseURL(baseURL))
	if err != nil {
		return nil, fmt.Errorf("creating gitlab client: %w", err)
	}
	return &gitlabClient{gl: gl}, nil
}

// ListOpenMRsByAuthor returns all open MRs for the given project authored by the given user.
// Each MR is fetched individually to obtain HeadPipeline status (the list endpoint
// returns BasicMergeRequest which omits that field).
func (c *gitlabClient) ListOpenMRsByAuthor(ctx context.Context, project, authorUsername string) ([]MergeRequest, error) {
	var iids []int64

	var page int64 = 1
	for {
		opts := &gogitlab.ListProjectMergeRequestsOptions{
			ListOptions: gogitlab.ListOptions{
				Page:    page,
				PerPage: 100,
			},
			State:          gogitlab.Ptr("opened"),
			AuthorUsername: gogitlab.Ptr(authorUsername),
		}
		mrs, resp, err := c.gl.MergeRequests.ListProjectMergeRequests(
			project,
			opts,
			gogitlab.WithContext(ctx),
		)
		if err != nil {
			return nil, fmt.Errorf("listing merge requests: %w", err)
		}
		for _, mr := range mrs {
			iids = append(iids, mr.IID)
		}
		if resp.NextPage == 0 {
			break
		}
		page = resp.NextPage
	}

	// Fetch each MR individually to get HeadPipeline (not available in list response).
	var result []MergeRequest
	for _, iid := range iids {
		mr, _, err := c.gl.MergeRequests.GetMergeRequest(project, iid, &gogitlab.GetMergeRequestsOptions{
			IncludeDivergedCommitsCount: gogitlab.Ptr(true),
		}, gogitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("fetching MR !%d: %w", iid, err)
		}
		m := MergeRequest{
			IID:         mr.IID,
			Title:       mr.Title,
			Description: mr.Description,
			NeedsRebase: mr.DivergedCommitsCount > 0,
		}
		if mr.HeadPipeline != nil {
			m.HeadPipelineID = mr.HeadPipeline.ID
			m.PipelineStatus = mr.HeadPipeline.Status
		}
		result = append(result, m)
	}
	return result, nil
}

// RebaseMR triggers a rebase on the given MR and polls until it completes.
func (c *gitlabClient) RebaseMR(ctx context.Context, project string, mrIID int64) error {
	_, err := c.gl.MergeRequests.RebaseMergeRequest(
		project,
		mrIID,
		nil,
		gogitlab.WithContext(ctx),
	)
	if err != nil {
		return fmt.Errorf("triggering rebase: %w", err)
	}

	deadline := time.Now().Add(2 * time.Minute)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case t := <-ticker.C:
			if t.After(deadline) {
				return fmt.Errorf("rebase timed out after 2 minutes for MR !%d", mrIID)
			}
			mr, _, err := c.gl.MergeRequests.GetMergeRequest(
				project,
				mrIID,
				nil,
				gogitlab.WithContext(ctx),
			)
			if err != nil {
				return fmt.Errorf("polling rebase status: %w", err)
			}
			if mr.MergeError != "" {
				return fmt.Errorf("rebase failed for MR !%d: %s", mrIID, mr.MergeError)
			}
			if !mr.RebaseInProgress {
				return nil
			}
		}
	}
}

// GetLatestMRPipeline returns the most recent pipeline for the given MR, or nil if none.
// The GitLab API returns pipelines sorted by ID descending (most recent first);
// index 0 is therefore the latest pipeline.
func (c *gitlabClient) GetLatestMRPipeline(ctx context.Context, project string, mrIID int64) (*Pipeline, error) {
	pipelines, _, err := c.gl.MergeRequests.ListMergeRequestPipelines(
		project,
		mrIID,
		gogitlab.WithContext(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("listing MR pipelines: %w", err)
	}
	if len(pipelines) == 0 {
		return nil, nil
	}
	p := pipelines[0]
	var createdAt time.Time
	if p.CreatedAt != nil {
		createdAt = *p.CreatedAt
	}
	return &Pipeline{
		ID:        p.ID,
		Status:    p.Status,
		CreatedAt: createdAt,
	}, nil
}

// MergeMR accepts (merges) the given MR.
func (c *gitlabClient) MergeMR(ctx context.Context, project string, mrIID int64) error {
	_, _, err := c.gl.MergeRequests.AcceptMergeRequest(
		project,
		mrIID,
		nil,
		gogitlab.WithContext(ctx),
	)
	if err != nil {
		return fmt.Errorf("merging MR !%d: %w", mrIID, err)
	}
	return nil
}

// RetryPipeline retries all failed jobs in the given pipeline.
func (c *gitlabClient) RetryPipeline(ctx context.Context, project string, pipelineID int64) error {
	_, _, err := c.gl.Pipelines.RetryPipelineBuild(project, pipelineID, gogitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("retrying pipeline %d: %w", pipelineID, err)
	}
	return nil
}
