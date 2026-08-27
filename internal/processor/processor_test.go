package processor_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	internalgitlab "github.com/inemesis/gitlab-rebaseur/internal/gitlab"
	"github.com/inemesis/gitlab-rebaseur/internal/processor"
)

type mockClient struct {
	mrs              []internalgitlab.MergeRequest
	rebaseErr        map[int64]error
	pipelineResults  map[int64]*internalgitlab.Pipeline
	mergeErr         map[int64]error
	mergeCalled      map[int64]bool
	retryCalled      map[int64]bool
	retryPipelineErr map[int64]error
}

func (m *mockClient) ListOpenMRsByAuthor(_ context.Context, _, _ string) ([]internalgitlab.MergeRequest, error) {
	return m.mrs, nil
}

func (m *mockClient) RebaseMR(_ context.Context, _ string, mrIID int64) error {
	if m.rebaseErr != nil {
		if err, ok := m.rebaseErr[mrIID]; ok {
			return err
		}
	}
	return nil
}

func (m *mockClient) GetLatestMRPipeline(_ context.Context, _ string, mrIID int64) (*internalgitlab.Pipeline, error) {
	if p, ok := m.pipelineResults[mrIID]; ok {
		return p, nil
	}
	return nil, nil
}

func (m *mockClient) MergeMR(_ context.Context, _ string, mrIID int64) error {
	if m.mergeCalled == nil {
		m.mergeCalled = make(map[int64]bool)
	}
	m.mergeCalled[mrIID] = true
	if m.mergeErr != nil {
		if err, ok := m.mergeErr[mrIID]; ok {
			return err
		}
	}
	return nil
}

func (m *mockClient) RetryPipeline(_ context.Context, _ string, pipelineID int64) error {
	if m.retryCalled == nil {
		m.retryCalled = make(map[int64]bool)
	}
	m.retryCalled[pipelineID] = true
	if m.retryPipelineErr != nil {
		if err, ok := m.retryPipelineErr[pipelineID]; ok {
			return err
		}
	}
	return nil
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func newProc(client internalgitlab.Client) *processor.Processor {
	p := processor.New(client, newTestLogger())
	p.SetPipelinePollInterval(100 * time.Millisecond) // fast for tests
	return p
}

func TestRun_HappyPath(t *testing.T) {
	now := time.Now()
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 42, Title: "Update dep", PipelineStatus: "success", NeedsRebase: true},
		},
		pipelineResults: map[int64]*internalgitlab.Pipeline{
			42: {ID: 100, Status: "success", CreatedAt: now.Add(5 * time.Second)},
		},
	}

	proc := newProc(client)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if !client.mergeCalled[42] {
		t.Error("expected MergeMR to be called for !42")
	}
}

func TestRun_NoRebaseNeeded_RetryPipeline(t *testing.T) {
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 43, Title: "Update dep", PipelineStatus: "failed", HeadPipelineID: 200, NeedsRebase: false},
		},
		pipelineResults: map[int64]*internalgitlab.Pipeline{
			43: {ID: 200, Status: "success", CreatedAt: time.Time{}},
		},
	}

	proc := newProc(client)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if client.retryCalled == nil || !client.retryCalled[200] {
		t.Error("expected RetryPipeline to be called for pipeline 200")
	}
	if !client.mergeCalled[43] {
		t.Error("expected MergeMR to be called for !43")
	}
}

func TestRun_FilteredOutMajorPipeline(t *testing.T) {
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 57, Title: "Update dep", PipelineStatus: "success", Description: "| major |"},
		},
	}

	proc := newProc(client)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if client.mergeCalled[57] {
		t.Error("MergeMR should not have been called for filtered MR !57")
	}
}

func TestRun_FilteredOutFailedPipeline(t *testing.T) {
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 57, Title: "Update dep", PipelineStatus: "canceled"},
		},
	}

	proc := newProc(client)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if client.mergeCalled[57] {
		t.Error("MergeMR should not have been called for filtered MR !57")
	}
}

func TestRun_RebaseFailure_ContinuesToNextMR(t *testing.T) {
	now := time.Now()
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 10, Title: "Fails rebase"},
			{IID: 11, Title: "Succeeds"},
		},
		rebaseErr: map[int64]error{
			10: errors.New("conflict detected"),
		},
		pipelineResults: map[int64]*internalgitlab.Pipeline{
			11: {ID: 200, Status: "success", CreatedAt: now.Add(5 * time.Second)},
		},
	}

	proc := newProc(client)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if client.mergeCalled[10] {
		t.Error("MergeMR should not have been called for !10 (rebase failed)")
	}
	if !client.mergeCalled[11] {
		t.Error("MergeMR should have been called for !11")
	}
}

func TestRun_PipelineFailure(t *testing.T) {
	now := time.Now()
	client := &mockClient{
		mrs: []internalgitlab.MergeRequest{
			{IID: 20, Title: "Pipeline fails"},
		},
		pipelineResults: map[int64]*internalgitlab.Pipeline{
			20: {ID: 300, Status: "failed", CreatedAt: now.Add(5 * time.Second)},
		},
	}

	proc := newProc(client)
	err := proc.Run(context.Background(), "group/project", "renovate-bot")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if client.mergeCalled[20] {
		t.Error("MergeMR should not have been called for !20 (pipeline failed)")
	}
}
