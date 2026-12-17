package controller

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
)

func (server *repoServer) GetRepoHead(ctx context.Context, _ *controllerv1.GetRepoHeadRequest) (*controllerv1.GetRepoHeadResponse, error) {
	head, err := server.catalog.head(ctx)
	if err != nil {
		return nil, err
	}
	return server.catalog.headMessage(head), nil
}

func (w *catalogWorkspace) headMessage(head catalogHead) *controllerv1.GetRepoHeadResponse {
	return &controllerv1.GetRepoHeadResponse{
		HeadRevision:         head.revision,
		Branch:               head.branch,
		HasRemote:            w.hasConfiguredRemote(),
		CleanWorktree:        head.clean,
		SyncStatus:           head.state.SyncStatus,
		LastSyncError:        head.state.LastSyncError,
		LastSuccessfulPullAt: head.state.LastSuccessfulPullAt,
	}
}

func (server *repoServer) ListRepoFiles(_ context.Context, req *controllerv1.ListRepoFilesRequest) (*controllerv1.ListRepoFilesResponse, error) {
	return repoFilesMessage(server.catalog.listFiles(req.GetPath(), req.GetRecursive()))
}

func repoFilesMessage(entries []repo.FileEntry, err error) (*controllerv1.ListRepoFilesResponse, error) {
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrRepoPathInvalid):
			return nil, rpcError(connect.CodeInvalidArgument, err)
		case errors.Is(err, repo.ErrRepoPathNotFound), errors.Is(err, repo.ErrRepoPathNotDirectory):
			return nil, rpcError(connect.CodeNotFound, err)
		default:
			return nil, rpcError(connect.CodeInternal, err)
		}
	}
	response := &controllerv1.ListRepoFilesResponse{Entries: make([]*controllerv1.RepoFileEntry, 0, len(entries))}
	for _, entry := range entries {
		response.Entries = append(response.Entries, &controllerv1.RepoFileEntry{
			Path:  entry.Path,
			Name:  entry.Name,
			IsDir: entry.IsDir,
			Size:  entry.Size,
		})
	}
	return response, nil
}

func (server *repoServer) GetRepoFile(ctx context.Context, req *controllerv1.GetRepoFileRequest) (*controllerv1.GetRepoFileResponse, error) {
	if req == nil || req.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "path is required")
	}
	file, err := server.catalog.readFile(req.GetPath())
	if err != nil {
		return nil, err
	}
	response := &controllerv1.GetRepoFileResponse{
		Path:    file.Path,
		Content: file.Content,
		Size:    file.Size,
	}
	if repo.IsEncryptedFilePath(file.Path) {
		info, _ := connect.CallInfoForServerContext(ctx)
		info.ResponseHeader().Set("Cache-Control", "private, no-store")
		info.ResponseHeader().Set("Pragma", "no-cache")
		info.ResponseHeader().Set("Expires", "0")
	}
	return response, nil
}

func (server *repoServer) ListRepoCommits(_ context.Context, req *controllerv1.ListRepoCommitsRequest) (*controllerv1.ListRepoCommitsResponse, error) {
	if req == nil {
		req = &controllerv1.ListRepoCommitsRequest{}
	}
	commits, nextCursor, err := server.catalog.listCommits(req.GetCursor(), req.GetPageSize())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	response := &controllerv1.ListRepoCommitsResponse{
		Commits:    make([]*controllerv1.RepoCommitSummary, 0, len(commits)),
		NextCursor: nextCursor,
	}
	for _, commit := range commits {
		response.Commits = append(response.Commits, &controllerv1.RepoCommitSummary{
			CommitId:    commit.CommitID,
			Subject:     commit.Subject,
			CommittedAt: commit.CommittedAt,
		})
	}
	return response, nil
}

func (server *repoServer) ValidateRepo(_ context.Context, _ *controllerv1.ValidateRepoRequest) (*controllerv1.ValidateRepoResponse, error) {
	validationErrors := server.catalog.validate()
	response := &controllerv1.ValidateRepoResponse{Errors: make([]*controllerv1.RepoValidationError, 0, len(validationErrors))}
	for _, validationError := range validationErrors {
		response.Errors = append(response.Errors, &controllerv1.RepoValidationError{
			Path:    validationError.Path,
			Line:    validationError.Line,
			Message: validationError.Message,
		})
	}
	return response, nil
}
