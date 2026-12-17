package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) repoCommand() *cobra.Command {
	return group("repo", "Low-level repository file operations",
		application.repoHeadCommand(),
		application.repoFilesCommand(),
		application.repoGetCommand(),
		application.repoEditCommand(),
		application.repoUpdateCommand(),
		application.repoMkdirCommand(),
		application.repoMoveCommand(),
		application.repoRemoveCommand(),
		application.repoHistoryCommand(),
		application.repoSyncCommand(),
		application.repoValidateCommand(),
	)
}

func (application *app) repoMkdirCommand() *cobra.Command {
	cmd := command("mkdir <path>", "Create a repository directory", cobra.ExactArgs(1))
	message := addMessageFlag(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		baseRevision, err := application.currentRepoRevision()
		if err != nil {
			return err
		}
		response, err := application.client.repoCommands.CreateRepoDirectory(application.ctx, &controllerv1.CreateRepoDirectoryRequest{Path: args[0], BaseRevision: baseRevision, CommitMessage: *message})
		if err != nil {
			return repoWriteError(err)
		}
		return application.printRepoWriteMessage(response)
	}
	return cmd
}

func (application *app) repoMoveCommand() *cobra.Command {
	cmd := command("mv <source> <destination>", "Move a repository path", cobra.ExactArgs(2))
	message := addMessageFlag(cmd)
	yes := addYesFlag(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := application.confirmDestructive(fmt.Sprintf("This will move repository path %q to %q.", args[0], args[1]), yes); err != nil {
			return err
		}
		baseRevision, err := application.currentRepoRevision()
		if err != nil {
			return err
		}
		response, err := application.client.repoCommands.MoveRepoPath(application.ctx, &controllerv1.MoveRepoPathRequest{SourcePath: args[0], DestinationPath: args[1], BaseRevision: baseRevision, CommitMessage: *message})
		if err != nil {
			return repoWriteError(err)
		}
		return application.printRepoWriteMessage(response)
	}
	return cmd
}

func (application *app) repoRemoveCommand() *cobra.Command {
	cmd := command("rm <path>", "Remove a repository path", cobra.ExactArgs(1))
	message := addMessageFlag(cmd)
	yes := addYesFlag(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := application.confirmDestructive(fmt.Sprintf("This will permanently delete repository path %q.", args[0]), yes); err != nil {
			return err
		}
		baseRevision, err := application.currentRepoRevision()
		if err != nil {
			return err
		}
		response, err := application.client.repoCommands.DeleteRepoPath(application.ctx, &controllerv1.DeleteRepoPathRequest{Path: args[0], BaseRevision: baseRevision, CommitMessage: *message})
		if err != nil {
			return repoWriteError(err)
		}
		return application.printRepoWriteMessage(response)
	}
	return cmd
}

func (application *app) repoEditCommand() *cobra.Command {
	cmd := command("edit <path>", "Edit a repository file", cobra.ExactArgs(1))
	create := cmd.Flags().Bool("create", false, "create the file when it does not exist")
	message := addMessageFlag(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		repoPath := args[0]
		baseRevision, err := application.currentRepoRevision()
		if err != nil {
			return err
		}
		content := ""
		fileResponse, err := application.client.repos.GetRepoFile(application.ctx, &controllerv1.GetRepoFileRequest{Path: repoPath})
		if err != nil {
			if !*create || connect.CodeOf(err) != connect.CodeNotFound {
				return err
			}
		} else {
			content = fileResponse.GetContent()
		}
		updatedContent, changed, err := editText(application.ctx, content, "composia-repo-*", 0o600)
		if err != nil {
			return err
		}
		if !changed {
			_, err := fmt.Fprintln(application.out, "unchanged")
			return err
		}
		response, err := application.client.repoCommands.UpdateRepoFile(application.ctx, &controllerv1.UpdateRepoFileRequest{Path: repoPath, Content: updatedContent, BaseRevision: baseRevision, CommitMessage: *message})
		if err != nil {
			return repoWriteError(err)
		}
		return application.printRepoWriteMessage(response)
	}
	return cmd
}

func (application *app) repoUpdateCommand() *cobra.Command {
	cmd := command("update <path>", "Update a repository file", cobra.ExactArgs(1))
	filePath := cmd.Flags().String("file", "", "required local file to read; use - for stdin")
	message := addMessageFlag(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if *filePath == "" {
			return errorsWithUsage("file is required", cmd.UseLine())
		}
		content, err := readContentSource(*filePath)
		if err != nil {
			return err
		}
		baseRevision, err := application.currentRepoRevision()
		if err != nil {
			return err
		}
		response, err := application.client.repoCommands.UpdateRepoFile(application.ctx, &controllerv1.UpdateRepoFileRequest{Path: args[0], Content: content, BaseRevision: baseRevision, CommitMessage: *message})
		if err != nil {
			return repoWriteError(err)
		}
		return application.printRepoWriteMessage(response)
	}
	return cmd
}

func (application *app) printRepoWriteMessage(message *controllerv1.RepoWriteResult) error {
	if application.isJSONOutput() {
		return application.printMessage(message)
	}
	return application.printRepoWriteResult(repoWriteResult{
		commitID:             message.GetCommitId(),
		syncStatus:           message.GetSyncStatus(),
		pushError:            message.GetPushError(),
		lastSuccessfulPullAt: message.GetLastSuccessfulPullAt(),
	})
}

func (application *app) repoHeadCommand() *cobra.Command {
	cmd := command("head", "Show repository HEAD", cobra.NoArgs)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.repos.GetRepoHead(application.ctx, &controllerv1.GetRepoHeadRequest{})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		head := response
		return application.writeKV([][2]string{
			{"head_revision", head.GetHeadRevision()},
			{"branch", head.GetBranch()},
			{"has_remote", boolText(head.GetHasRemote())},
			{"clean_worktree", boolText(head.GetCleanWorktree())},
			{"sync_status", head.GetSyncStatus()},
			{"last_sync_error", head.GetLastSyncError()},
			{"last_successful_pull_at", head.GetLastSuccessfulPullAt()},
		})
	}
	return cmd
}

func (application *app) repoFilesCommand() *cobra.Command {
	cmd := command("files [path]", "List repository files", cobra.MaximumNArgs(1))
	fs := cmd.Flags()
	recursive := fs.Bool("recursive", false, "include descendants")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		path := ""
		if len(args) == 1 {
			path = args[0]
		}
		response, err := application.client.repos.ListRepoFiles(application.ctx, &controllerv1.ListRepoFilesRequest{Path: path, Recursive: *recursive})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetEntries()))
		for _, entry := range response.GetEntries() {
			kind := "file"
			if entry.GetIsDir() {
				kind = "dir"
			}
			rows = append(rows, []string{kind, entry.GetPath(), entry.GetName(), int64Text(entry.GetSize())})
		}
		return application.writeTable([]string{"TYPE", "PATH", "NAME", "SIZE"}, rows)
	}
	return cmd
}

func (application *app) repoGetCommand() *cobra.Command {
	cmd := command("get <path>", "Print a repository file", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.repos.GetRepoFile(application.ctx, &controllerv1.GetRepoFileRequest{Path: args[0]})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		_, err = fmt.Fprint(application.out, response.GetContent())
		return err
	}
	return cmd
}

func (application *app) repoHistoryCommand() *cobra.Command {
	cmd := command("history", "List repository commits", cobra.NoArgs)
	fs := cmd.Flags()
	pageSize := fs.Uint32("page-size", 20, "page size")
	cursor := fs.String("cursor", "", "pagination cursor")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.repos.ListRepoCommits(application.ctx, &controllerv1.ListRepoCommitsRequest{PageSize: *pageSize, Cursor: *cursor})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetCommits()))
		for _, commit := range response.GetCommits() {
			rows = append(rows, []string{commit.GetCommitId(), commit.GetSubject(), commit.GetCommittedAt()})
		}
		if err := application.writeTable([]string{"COMMIT", "SUBJECT", "COMMITTED"}, rows); err != nil {
			return err
		}
		return application.writeCursor(response.GetNextCursor())
	}
	return cmd
}

func (application *app) repoSyncCommand() *cobra.Command {
	cmd := command("sync", "Sync repository remote", cobra.NoArgs)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.repoCommands.SyncRepo(application.ctx, &controllerv1.SyncRepoRequest{})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		sync := response
		return application.writeKV([][2]string{
			{"head_revision", sync.GetHeadRevision()},
			{"branch", sync.GetBranch()},
			{"sync_status", sync.GetSyncStatus()},
			{"last_sync_error", sync.GetLastSyncError()},
			{"last_successful_pull_at", sync.GetLastSuccessfulPullAt()},
		})
	}
	return cmd
}

func (application *app) repoValidateCommand() *cobra.Command {
	cmd := command("validate", "Validate repository files", cobra.NoArgs)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.repos.ValidateRepo(application.ctx, &controllerv1.ValidateRepoRequest{})
		if err != nil {
			return err
		}
		errors := response.GetErrors()
		if application.isJSONOutput() {
			if err := application.printMessage(response); err != nil {
				return err
			}
			if len(errors) > 0 {
				return fmt.Errorf("repo validation failed with %d error(s)", len(errors))
			}
			return nil
		}
		if len(errors) == 0 {
			_, err := fmt.Fprintln(application.out, "OK")
			return err
		}
		rows := make([][]string, 0, len(errors))
		for _, validationError := range errors {
			rows = append(rows, []string{validationError.GetPath(), uintText(validationError.GetLine()), validationError.GetMessage()})
		}
		if err := application.writeTable([]string{"PATH", "LINE", "MESSAGE"}, rows); err != nil {
			return err
		}
		return fmt.Errorf("repo validation failed with %d error(s)", len(errors))
	}
	return cmd
}

func (application *app) currentRepoRevision() (string, error) {
	response, err := application.client.repos.GetRepoHead(application.ctx, &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		return "", err
	}
	if response.GetHeadRevision() == "" {
		return "", errors.New("controller repo has no HEAD revision")
	}
	return response.GetHeadRevision(), nil
}

func readContentSource(path string) (string, error) {
	var content []byte
	var err error
	if path == "-" {
		content, err = io.ReadAll(os.Stdin)
	} else {
		content, err = os.ReadFile(path) //nolint:gosec
	}
	if err != nil {
		return "", fmt.Errorf("read %q: %w", path, err)
	}
	return string(content), nil
}
