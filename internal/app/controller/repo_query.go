package controller

import (
	"context"
	"errors"
	"sync"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type repoQueryServer struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	repoMu           *sync.Mutex
}

func (server *repoQueryServer) GetRepoHead(ctx context.Context, _ *controllerv1.GetRepoHeadRequest) (*controllerv1.GetRepoHeadResponse, error) {
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	headRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	branch, err := repo.CurrentBranch(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	cleanWorktree, err := repo.IsCleanWorkingTree(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	syncState, err := server.repoSyncState(ctx)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	response := &controllerv1.GetRepoHeadResponse{
		HeadRevision:         headRevision,
		Branch:               branch,
		HasRemote:            server.hasConfiguredRemote(),
		CleanWorktree:        cleanWorktree,
		SyncStatus:           syncState.SyncStatus,
		LastSyncError:        syncState.LastSyncError,
		LastSuccessfulPullAt: syncState.LastSuccessfulPullAt,
	}
	return response, nil
}

func (server *repoQueryServer) ListRepoFiles(_ context.Context, req *controllerv1.ListRepoFilesRequest) (*controllerv1.ListRepoFilesResponse, error) {
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	if req == nil {
		req = &controllerv1.ListRepoFilesRequest{}
	}
	entries, err := repo.ListFiles(server.cfg.RepoDir, req.GetPath(), req.GetRecursive())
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

func (server *repoQueryServer) GetRepoFile(ctx context.Context, req *controllerv1.GetRepoFileRequest) (*controllerv1.GetRepoFileResponse, error) {
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	if req == nil || req.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "path is required")
	}
	file, err := repo.ReadFile(server.cfg.RepoDir, req.GetPath())
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrRepoPathInvalid):
			return nil, rpcError(connect.CodeInvalidArgument, err)
		case errors.Is(err, repo.ErrRepoPathNotFound), errors.Is(err, repo.ErrRepoPathNotFile):
			return nil, rpcError(connect.CodeNotFound, err)
		default:
			return nil, rpcError(connect.CodeInternal, err)
		}
	}
	content, err := repoFileContent(server.cfg, file.Path, file.Content)
	if err != nil {
		if errors.Is(err, errSecretsNotConfigured) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		if errors.Is(err, errInvalidEncryptedPath) {
			return nil, rpcError(connect.CodeInvalidArgument, err)
		}
		return nil, rpcError(connect.CodeDataLoss, err)
	}
	response := &controllerv1.GetRepoFileResponse{
		Path:    file.Path,
		Content: content,
		Size:    int64(len(content)),
	}
	if repo.IsEncryptedFilePath(file.Path) {
		info, _ := connect.CallInfoForServerContext(ctx)
		info.ResponseHeader().Set("Cache-Control", "private, no-store")
		info.ResponseHeader().Set("Pragma", "no-cache")
		info.ResponseHeader().Set("Expires", "0")
	}
	return response, nil
}

func (server *repoQueryServer) ListRepoCommits(_ context.Context, req *controllerv1.ListRepoCommitsRequest) (*controllerv1.ListRepoCommitsResponse, error) {
	if req == nil {
		req = &controllerv1.ListRepoCommitsRequest{}
	}
	commits, nextCursor, err := repo.ListCommits(server.cfg.RepoDir, req.GetCursor(), req.GetPageSize())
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

func (server *repoQueryServer) ValidateRepo(_ context.Context, _ *controllerv1.ValidateRepoRequest) (*controllerv1.ValidateRepoResponse, error) {
	availableNodeIDs := make(map[string]struct{}, len(server.cfg.Nodes))
	for _, node := range server.cfg.Nodes {
		availableNodeIDs[node.ID] = struct{}{}
	}
	validationErrors := repo.ValidateRepo(server.cfg.RepoDir, availableNodeIDs)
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

func (server *repoQueryServer) hasConfiguredRemote() bool {
	return (&repoCommandServer{cfg: server.cfg}).hasConfiguredRemote()
}

func (server *repoQueryServer) repoSyncState(ctx context.Context) (store.RepoSyncState, error) {
	return (&repoCommandServer{db: server.db, cfg: server.cfg}).repoSyncState(ctx)
}
