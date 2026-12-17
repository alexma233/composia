package controller

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
)

type repoServer struct {
	catalog *catalogWorkspace
}

func (server *repoServer) SyncRepo(ctx context.Context, _ *controllerv1.SyncRepoRequest) (*controllerv1.SyncRepoResponse, error) {
	head, err := server.catalog.syncRepo(ctx)
	if err != nil {
		return nil, err
	}
	return &controllerv1.SyncRepoResponse{
		HeadRevision:         head.revision,
		Branch:               head.branch,
		SyncStatus:           head.state.SyncStatus,
		LastSyncError:        head.state.LastSyncError,
		LastSuccessfulPullAt: head.state.LastSuccessfulPullAt,
	}, nil
}

func repoWriteResponse(result repoWriteResult, err error) (*controllerv1.RepoWriteResult, error) {
	if err != nil {
		return nil, err
	}
	return repoWriteResultMessage(result), nil
}

func repoWriteResultMessage(result repoWriteResult) *controllerv1.RepoWriteResult {
	return &controllerv1.RepoWriteResult{
		CommitId:             result.CommitID,
		SyncStatus:           result.SyncStatus,
		PushError:            result.PushError,
		LastSuccessfulPullAt: result.LastSuccessfulPullAt,
	}
}

func (server *repoServer) UpdateRepoFile(ctx context.Context, req *controllerv1.UpdateRepoFileRequest) (*controllerv1.RepoWriteResult, error) {
	files := req.GetFiles()
	if len(files) == 0 {
		files = []*controllerv1.RepoFileUpdate{{Path: req.GetPath(), Content: req.GetContent()}}
	} else if req.GetPath() != "" || req.GetContent() != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "use either files or path and content")
	}
	return server.writeRepoFiles(ctx, files, req.GetBaseRevision(), req.GetCommitMessage(), false)
}

func (server *repoServer) CreateRepoFile(ctx context.Context, req *controllerv1.CreateRepoFileRequest) (*controllerv1.RepoWriteResult, error) {
	files := []*controllerv1.RepoFileUpdate{{Path: req.GetPath(), Content: req.GetContent()}}
	return server.writeRepoFiles(ctx, files, req.GetBaseRevision(), req.GetCommitMessage(), true)
}

func (server *repoServer) writeRepoFiles(ctx context.Context, files []*controllerv1.RepoFileUpdate, baseRevision, commitMessage string, createOnly bool) (*controllerv1.RepoWriteResult, error) {
	if baseRevision == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	paths := make([]string, 0, len(files))
	contents := make(map[string]string, len(files))
	for _, file := range files {
		path, err := repo.NormalizePath(file.GetPath())
		if err != nil || path == "" {
			return nil, rpcError(connect.CodeInvalidArgument, repo.ErrRepoPathInvalid)
		}
		if _, ok := contents[path]; ok {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "duplicate file path %q", path)
		}
		paths = append(paths, path)
		contents[path] = file.GetContent()
	}
	return repoWriteResponse(server.catalog.writeFiles(ctx, baseRevision, paths, contents, commitMessage, createOnly))
}

func (server *repoServer) CreateRepoServiceFolder(ctx context.Context, req *controllerv1.CreateRepoServiceFolderRequest) (*controllerv1.RepoWriteResult, error) {
	path, err := repo.NormalizePath(req.GetPath())
	if err != nil || path == "" || strings.Contains(path, "/") || repo.IsEncryptedFilePath(path) {
		return nil, rpcError(connect.CodeInvalidArgument, repo.ErrRepoPathInvalid)
	}
	if req.GetBaseRevision() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	return repoWriteResponse(server.catalog.createServiceFolder(ctx, req.GetBaseRevision(), path, req.GetCommitMessage()))
}

func (server *repoServer) CreateRepoDirectory(ctx context.Context, req *controllerv1.CreateRepoDirectoryRequest) (*controllerv1.RepoWriteResult, error) {
	if req == nil || req.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "path is required")
	}
	if req.GetBaseRevision() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	path, err := repo.NormalizePath(req.GetPath())
	if err != nil || path == "" {
		return nil, rpcError(connect.CodeInvalidArgument, repo.ErrRepoPathInvalid)
	}
	if repo.IsEncryptedFilePath(path) || repo.HasEncryptedParent(path) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "directories must not use the .enc suffix")
	}
	return repoWriteResponse(server.catalog.createDirectory(ctx, req.GetBaseRevision(), path, req.GetCommitMessage()))
}

func (server *repoServer) MoveRepoPath(ctx context.Context, req *controllerv1.MoveRepoPathRequest) (*controllerv1.RepoWriteResult, error) {
	if req == nil || req.GetSourcePath() == "" || req.GetDestinationPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "source_path and destination_path are required")
	}
	if req.GetBaseRevision() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	sourcePath, sourceErr := repo.NormalizePath(req.GetSourcePath())
	destinationPath, destinationErr := repo.NormalizePath(req.GetDestinationPath())
	if sourceErr != nil || destinationErr != nil || sourcePath == "" || destinationPath == "" {
		return nil, rpcError(connect.CodeInvalidArgument, repo.ErrRepoPathInvalid)
	}
	if repo.HasEncryptedParent(sourcePath) || repo.HasEncryptedParent(destinationPath) {
		return nil, rpcError(connect.CodeInvalidArgument, errInvalidEncryptedPath)
	}
	if repo.IsEncryptedFilePath(sourcePath) != repo.IsEncryptedFilePath(destinationPath) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "moves must not cross the .enc storage boundary")
	}
	if repo.IsEncryptedFilePath(sourcePath) && (!repo.IsValidEncryptedFilePath(sourcePath) || !repo.IsValidEncryptedFilePath(destinationPath)) {
		return nil, rpcError(connect.CodeInvalidArgument, errInvalidEncryptedPath)
	}
	return repoWriteResponse(server.catalog.movePath(ctx, req.GetBaseRevision(), sourcePath, destinationPath, req.GetCommitMessage()))
}

func (server *repoServer) DeleteRepoPath(ctx context.Context, req *controllerv1.DeleteRepoPathRequest) (*controllerv1.RepoWriteResult, error) {
	if req == nil || req.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "path is required")
	}
	if req.GetBaseRevision() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	return repoWriteResponse(server.catalog.deletePath(ctx, req.GetBaseRevision(), req.GetPath(), req.GetCommitMessage()))
}
