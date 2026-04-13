package cmd

import (
	"fmt"
	"log/slog"
	"os"

	internalgitlab "github.com/antoine-mazure/gitlab-rebaseur/internal/gitlab"
	"github.com/antoine-mazure/gitlab-rebaseur/internal/processor"
	"github.com/spf13/cobra"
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

func Execute() error {
	return rootCmd.Execute()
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
