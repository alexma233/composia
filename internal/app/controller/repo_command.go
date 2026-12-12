package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type repoWriteResult struct {
	CommitID             string
	SyncStatus           string
	PushError            string
	LastSuccessfulPullAt string
}

type repoCommandServer struct {
	db                *store.DB
	cfg               *config.ControllerConfig
	availableNodeIDs  map[string]struct{}
	repoMu            *sync.Mutex
	updateTaskIDs     []string
	syncMu            sync.Mutex
	pushCurrentBranch func(repoDir, remoteURL, branch, authUsername, authToken string) error
}

func (server *repoCommandServer) SyncRepo(ctx context.Context, _ *controllerv1.SyncRepoRequest) (*controllerv1.SyncRepoResponse, error) {
	if !server.hasConfiguredRemote() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "repo remote sync is not configured")
	}
	if server.cfg.Git.LocalFirstEnabled() {
		if _, _, err := server.syncLocalFirstRepo(ctx); err != nil {
			return nil, err
		}
		server.repoLock().Lock()
		defer server.repoLock().Unlock()
	} else {
		server.repoLock().Lock()
		defer server.repoLock().Unlock()
		if _, err := server.syncRepoLocked(ctx); err != nil {
			return nil, err
		}
	}
	if err := server.refreshDeclaredServices(ctx); err != nil {
		return nil, err
	}
	headRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	branch, err := repo.CurrentBranch(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	syncState, err := server.repoSyncState(ctx)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &controllerv1.SyncRepoResponse{
		HeadRevision:         headRevision,
		Branch:               branch,
		SyncStatus:           syncState.SyncStatus,
		LastSyncError:        syncState.LastSyncError,
		LastSuccessfulPullAt: syncState.LastSuccessfulPullAt,
	}, nil
}

func repoWriteResultMessage(result repoWriteResult) *controllerv1.RepoWriteResult {
	return &controllerv1.RepoWriteResult{
		CommitId:             result.CommitID,
		SyncStatus:           result.SyncStatus,
		PushError:            result.PushError,
		LastSuccessfulPullAt: result.LastSuccessfulPullAt,
	}
}

func (server *repoCommandServer) UpdateRepoFile(ctx context.Context, req *controllerv1.UpdateRepoFileRequest) (*controllerv1.RepoWriteResult, error) {
	files := req.GetFiles()
	if len(files) == 0 {
		files = []*controllerv1.RepoFileUpdate{{Path: req.GetPath(), Content: req.GetContent()}}
	} else if req.GetPath() != "" || req.GetContent() != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "use either files or path and content")
	}
	return server.writeRepoFiles(ctx, files, req.GetBaseRevision(), req.GetCommitMessage(), false)
}

func (server *repoCommandServer) CreateRepoFile(ctx context.Context, req *controllerv1.CreateRepoFileRequest) (*controllerv1.RepoWriteResult, error) {
	files := []*controllerv1.RepoFileUpdate{{Path: req.GetPath(), Content: req.GetContent()}}
	return server.writeRepoFiles(ctx, files, req.GetBaseRevision(), req.GetCommitMessage(), true)
}

func (server *repoCommandServer) writeRepoFiles(ctx context.Context, files []*controllerv1.RepoFileUpdate, baseRevision, commitMessage string, createOnly bool) (*controllerv1.RepoWriteResult, error) {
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
	result, err := server.runRepoWrite(ctx, baseRevision, paths, func(baseSyncState store.RepoSyncState) (repoWriteResult, error) {
		return server.writeRepoFilesTransaction(ctx, paths, contents, commitMessage, baseSyncState, createOnly)
	})
	if err != nil {
		return nil, err
	}
	return repoWriteResultMessage(result), nil
}

func (server *repoCommandServer) CreateRepoServiceFolder(ctx context.Context, req *controllerv1.CreateRepoServiceFolderRequest) (*controllerv1.RepoWriteResult, error) {
	path, err := repo.NormalizePath(req.GetPath())
	if err != nil || path == "" || strings.Contains(path, "/") || repo.IsEncryptedFilePath(path) {
		return nil, rpcError(connect.CodeInvalidArgument, repo.ErrRepoPathInvalid)
	}
	if req.GetBaseRevision() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	result, err := server.runRepoWrite(ctx, req.GetBaseRevision(), []string{path}, func(baseSyncState store.RepoSyncState) (repoWriteResult, error) {
		paths, err := repo.CreateServiceFolder(server.cfg.RepoDir, path)
		if err != nil {
			return repoWriteResult{}, mapRepoMutationError(err)
		}
		message := req.GetCommitMessage()
		if message == "" {
			message = defaultRepoCommitMessage("add", path)
		}
		commitID, err := server.commitRepoPaths(path, paths, message)
		if err != nil {
			if _, rollbackErr := repo.DeletePath(server.cfg.RepoDir, path); rollbackErr != nil {
				return repoWriteResult{}, rpcError(connect.CodeInternal, errors.Join(err, rollbackErr))
			}
			return repoWriteResult{}, err
		}
		return server.finalizeRepoWrite(ctx, commitID, baseSyncState)
	})
	if err != nil {
		return nil, err
	}
	return repoWriteResultMessage(result), nil
}

func (server *repoCommandServer) CreateRepoDirectory(ctx context.Context, req *controllerv1.CreateRepoDirectoryRequest) (*controllerv1.RepoWriteResult, error) {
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
	result, err := server.runRepoWrite(ctx, req.GetBaseRevision(), []string{path}, func(baseSyncState store.RepoSyncState) (repoWriteResult, error) {
		return server.createRepoDirectoryTransaction(ctx, path, req.GetCommitMessage(), baseSyncState)
	})
	if err != nil {
		return nil, err
	}
	return repoWriteResultMessage(result), nil
}

func (server *repoCommandServer) MoveRepoPath(ctx context.Context, req *controllerv1.MoveRepoPathRequest) (*controllerv1.RepoWriteResult, error) {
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
	result, err := server.runRepoWrite(ctx, req.GetBaseRevision(), []string{sourcePath, destinationPath}, func(baseSyncState store.RepoSyncState) (repoWriteResult, error) {
		return server.moveRepoPathTransaction(ctx, sourcePath, destinationPath, req.GetCommitMessage(), baseSyncState)
	})
	if err != nil {
		return nil, err
	}
	return repoWriteResultMessage(result), nil
}

func (server *repoCommandServer) DeleteRepoPath(ctx context.Context, req *controllerv1.DeleteRepoPathRequest) (*controllerv1.RepoWriteResult, error) {
	if req == nil || req.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "path is required")
	}
	if req.GetBaseRevision() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required")
	}
	result, err := server.runRepoWrite(ctx, req.GetBaseRevision(), []string{req.GetPath()}, func(baseSyncState store.RepoSyncState) (repoWriteResult, error) {
		return server.deleteRepoPathTransaction(ctx, req.GetPath(), req.GetCommitMessage(), baseSyncState)
	})
	if err != nil {
		return nil, err
	}
	return repoWriteResultMessage(result), nil
}

func (server *repoCommandServer) repoLock() *sync.Mutex {
	if server.repoMu == nil {
		server.repoMu = &sync.Mutex{}
	}
	return server.repoMu
}

func (server *repoCommandServer) runRepoWrite(ctx context.Context, baseRevision string, relativePaths []string, run func(baseSyncState store.RepoSyncState) (repoWriteResult, error)) (repoWriteResult, error) {
	server.repoLock().Lock()
	defer server.repoLock().Unlock()
	if err := ctx.Err(); err != nil {
		return repoWriteResult{}, rpcError(connect.CodeCanceled, err)
	}

	baseSyncState, err := server.prepareRepoWritePaths(ctx, baseRevision, relativePaths)
	if err != nil {
		return repoWriteResult{}, err
	}
	return run(baseSyncState)
}

func (server *repoCommandServer) hasConfiguredRemote() bool {
	return server.cfg != nil && server.cfg.Git != nil && strings.TrimSpace(server.cfg.Git.RemoteURL) != ""
}

func (server *repoCommandServer) repoSyncState(ctx context.Context) (store.RepoSyncState, error) {
	if !server.hasConfiguredRemote() {
		return store.RepoSyncState{SyncStatus: store.RepoSyncStatusLocalOnly}, nil
	}
	if server.db == nil {
		return store.RepoSyncState{SyncStatus: store.RepoSyncStatusUnknown}, nil
	}
	state, err := server.db.GetRepoSyncState(ctx)
	if err != nil {
		return store.RepoSyncState{}, err
	}
	if state.SyncStatus == "" {
		state.SyncStatus = store.RepoSyncStatusUnknown
	}
	return state, nil
}

func (server *repoCommandServer) configuredRemoteBranch() (string, error) {
	if server.cfg != nil && server.cfg.Git != nil && strings.TrimSpace(server.cfg.Git.Branch) != "" {
		return strings.TrimSpace(server.cfg.Git.Branch), nil
	}
	branch, err := repo.CurrentBranch(server.cfg.RepoDir)
	if err != nil {
		return "", err
	}
	if branch == "" {
		return "", errors.New("cannot determine repo branch for remote sync")
	}
	return branch, nil
}

func (server *repoCommandServer) configuredGitAuthToken() (string, error) {
	if server.cfg == nil || server.cfg.Git == nil || server.cfg.Git.Auth == nil {
		return "", nil
	}
	return strings.TrimSpace(server.cfg.Git.Auth.Token), nil
}

func (server *repoCommandServer) configuredGitAuthUsername() string {
	if server.cfg == nil || server.cfg.Git == nil || server.cfg.Git.Auth == nil {
		return ""
	}
	return strings.TrimSpace(server.cfg.Git.Auth.Username)
}

func (server *repoCommandServer) persistRepoSyncState(ctx context.Context, state store.RepoSyncState) error {
	if server.db == nil {
		return nil
	}
	return server.db.UpsertRepoSyncState(ctx, state)
}

func (server *repoCommandServer) ensureCleanWorktree() error {
	cleanWorktree, err := repo.IsCleanWorkingTree(server.cfg.RepoDir)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	if !cleanWorktree {
		return connect.NewError(connect.CodeFailedPrecondition, "repo working tree is not clean")
	}
	return nil
}

func (server *repoCommandServer) syncRepoLocked(ctx context.Context) (store.RepoSyncState, error) {
	if !server.hasConfiguredRemote() {
		return store.RepoSyncState{SyncStatus: store.RepoSyncStatusLocalOnly}, connect.NewError(connect.CodeFailedPrecondition, "repo remote sync is not configured")
	}
	if err := server.ensureCleanWorktree(); err != nil {
		return store.RepoSyncState{}, err
	}
	branch, err := server.configuredRemoteBranch()
	if err != nil {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	authToken, err := server.configuredGitAuthToken()
	if err != nil {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	previousState, err := server.repoSyncState(ctx)
	if err != nil {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	pulledAt := time.Now().UTC().Format(time.RFC3339)
	if err := repo.FetchAndFastForward(server.cfg.RepoDir, strings.TrimSpace(server.cfg.Git.RemoteURL), branch, server.configuredGitAuthUsername(), authToken); err != nil {
		state := store.RepoSyncState{
			SyncStatus:           store.RepoSyncStatusPullFailed,
			LastSyncError:        err.Error(),
			LastSuccessfulPullAt: previousState.LastSuccessfulPullAt,
		}
		if persistErr := server.persistRepoSyncState(ctx, state); persistErr != nil {
			return store.RepoSyncState{}, rpcError(connect.CodeInternal, persistErr)
		}
		return state, rpcError(connect.CodeFailedPrecondition, err)
	}
	state := store.RepoSyncState{
		SyncStatus:           store.RepoSyncStatusSynced,
		LastSyncError:        "",
		LastSuccessfulPullAt: pulledAt,
	}
	if err := server.persistRepoSyncState(ctx, state); err != nil {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	return state, nil
}

func (server *repoCommandServer) prepareRepoWritePaths(ctx context.Context, baseRevision string, relativePaths []string) (store.RepoSyncState, error) {
	if err := server.syncRepoBeforeWrite(ctx); err != nil {
		return store.RepoSyncState{}, err
	}
	if err := server.verifyRepoWriteBaseRevision(baseRevision); err != nil {
		return store.RepoSyncState{}, err
	}
	if err := server.verifyRepoWriteAllowed(ctx, relativePaths...); err != nil {
		return store.RepoSyncState{}, err
	}
	return server.repoSyncState(ctx)
}

func (server *repoCommandServer) syncRepoBeforeWrite(ctx context.Context) error {
	if !server.hasConfiguredRemote() || server.cfg.Git.LocalFirstEnabled() {
		return nil
	}
	_, err := server.syncRepoLocked(ctx)
	return err
}

func (server *repoCommandServer) verifyRepoWriteBaseRevision(baseRevision string) error {
	currentRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	if currentRevision != baseRevision {
		return connect.Errorf(connect.CodeFailedPrecondition, "base_revision %q does not match current HEAD %q", baseRevision, currentRevision)
	}
	return nil
}

func (server *repoCommandServer) verifyRepoWriteAllowed(ctx context.Context, relativePaths ...string) error {
	if err := server.ensureCleanWorktree(); err != nil {
		return err
	}
	return server.ensureRepoPathsUnlocked(ctx, relativePaths...)
}

func (server *repoCommandServer) refreshDeclaredServices(ctx context.Context) error {
	if server.db == nil {
		return nil
	}
	services, err := repo.DiscoverServices(server.cfg.RepoDir, server.availableNodeIDs)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	declaredServices := make(map[string][]string, len(services))
	for _, service := range services {
		declaredServices[service.Name] = append([]string(nil), service.TargetNodes...)
	}
	if err := server.db.SyncDeclaredServices(ctx, declaredServices); err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	return nil
}

func (server *repoCommandServer) ensureRepoPathsUnlocked(ctx context.Context, relativePaths ...string) error {
	if server.db == nil {
		return nil
	}
	services, err := repo.DiscoverServices(server.cfg.RepoDir, server.availableNodeIDs)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	for _, relativePath := range relativePaths {
		cleanPath := filepath.ToSlash(filepath.Clean(relativePath))
		for _, service := range services {
			serviceDir, err := filepath.Rel(server.cfg.RepoDir, service.Directory)
			if err != nil {
				return rpcError(connect.CodeInternal, fmt.Errorf("resolve service directory: %w", err))
			}
			serviceDir = filepath.ToSlash(filepath.Clean(serviceDir))
			if !pathHitsServiceDir(cleanPath, serviceDir) {
				continue
			}
			active, err := server.db.HasActiveServiceTask(ctx, service.Name, server.updateTaskIDs...)
			if err != nil {
				return rpcError(connect.CodeInternal, err)
			}
			if active {
				return connect.Errorf(connect.CodeFailedPrecondition, "service %q has an active task", service.Name)
			}
		}
	}
	return nil
}

func pathHitsServiceDir(targetPath, serviceDir string) bool {
	if targetPath == serviceDir {
		return true
	}
	return strings.HasPrefix(targetPath, serviceDir+"/")
}

func (server *repoCommandServer) writeRepoFilesTransaction(ctx context.Context, paths []string, contents map[string]string, commitMessage string, baseSyncState store.RepoSyncState, createOnly bool) (_ repoWriteResult, retErr error) {
	if err := repo.ValidateEncryptedFilePaths(paths); err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	dir := server.cfg.RepoDir
	previous := make(map[string]repo.FileContent, len(paths))
	for _, path := range paths {
		stored, err := storedRepoFileContent(server.cfg, path, contents[path])
		if err != nil {
			switch {
			case errors.Is(err, errSecretsNotConfigured):
				return repoWriteResult{}, rpcError(connect.CodeFailedPrecondition, err)
			case errors.Is(err, errInvalidEncryptedPath):
				return repoWriteResult{}, rpcError(connect.CodeInvalidArgument, err)
			default:
				return repoWriteResult{}, rpcError(connect.CodeInternal, err)
			}
		}
		contents[path] = stored
		if !createOnly {
			file, err := repo.ReadFile(dir, path)
			if err == nil {
				previous[path] = file
			} else if !errors.Is(err, repo.ErrRepoPathNotFound) {
				return repoWriteResult{}, mapRepoMutationError(err)
			}
		}
	}

	written := 0
	committed := false
	var createdDirs []string
	defer func() {
		if committed {
			return
		}
		for i := written - 1; i >= 0; i-- {
			path := paths[i]
			var err error
			if old, ok := previous[path]; ok {
				_, err = repo.WriteFile(dir, path, old.Content)
			} else {
				err = os.Remove(filepath.Join(dir, path))
			}
			if err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("restore %q: %w", path, err))
			}
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			if err := os.Remove(createdDirs[i]); err != nil && !errors.Is(err, os.ErrNotExist) {
				retErr = errors.Join(retErr, fmt.Errorf("remove new directory: %w", err))
			}
		}
	}()
	for i, path := range paths {
		var err error
		if _, exists := previous[path]; exists {
			// A failed write can already have truncated the previous file.
			written = i + 1
			_, err = repo.WriteFile(dir, path, contents[path])
		} else {
			_, err = repo.CreateFileTrackingParents(dir, path, contents[path], &createdDirs)
		}
		if err != nil {
			return repoWriteResult{}, mapRepoMutationError(err)
		}
		written = i + 1
	}
	commitID, err := server.commitRepoPaths(paths[0], paths, commitMessage)
	if err != nil {
		return repoWriteResult{}, err
	}
	committed = true
	return server.finalizeRepoWrite(ctx, commitID, baseSyncState)
}

func (server *repoCommandServer) createRepoDirectoryTransaction(ctx context.Context, relativePath, commitMessage string, baseSyncState store.RepoSyncState) (_ repoWriteResult, retErr error) {
	snapshot, err := repo.CapturePath(server.cfg.RepoDir, relativePath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(snapshot) }()
	committed := false
	createdPath, err := repo.CreateDirectory(server.cfg.RepoDir, relativePath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() {
		if retErr == nil || committed {
			return
		}
		_ = repo.RestorePath(server.cfg.RepoDir, snapshot)
	}()
	message := commitMessage
	if message == "" {
		message = defaultRepoCommitMessage("add", createdPath)
	}
	commitID, err := server.commitRepoPaths(createdPath, []string{createdPath}, message)
	if err != nil {
		return repoWriteResult{}, err
	}
	committed = true
	return server.finalizeRepoWrite(ctx, commitID, baseSyncState)
}

func (server *repoCommandServer) moveRepoPathTransaction(ctx context.Context, sourcePath, destinationPath, commitMessage string, baseSyncState store.RepoSyncState) (_ repoWriteResult, retErr error) {
	sourceSnapshot, err := repo.CapturePath(server.cfg.RepoDir, sourcePath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(sourceSnapshot) }()
	destinationSnapshot, err := repo.CapturePath(server.cfg.RepoDir, destinationPath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(destinationSnapshot) }()
	committed := false
	movedSource, movedDestination, err := repo.MovePath(server.cfg.RepoDir, sourcePath, destinationPath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() {
		if retErr == nil || committed {
			return
		}
		_ = repo.RestorePath(server.cfg.RepoDir, destinationSnapshot)
		_ = repo.RestorePath(server.cfg.RepoDir, sourceSnapshot)
	}()
	message := commitMessage
	if message == "" {
		message = fmt.Sprintf("move %s to %s", movedSource, movedDestination)
	}
	commitID, err := server.commitRepoPaths(movedDestination, []string{movedSource, movedDestination}, message)
	if err != nil {
		return repoWriteResult{}, err
	}
	committed = true
	return server.finalizeRepoWrite(ctx, commitID, baseSyncState)
}

func (server *repoCommandServer) deleteRepoPathTransaction(ctx context.Context, relativePath, commitMessage string, baseSyncState store.RepoSyncState) (_ repoWriteResult, retErr error) {
	snapshot, err := repo.CapturePath(server.cfg.RepoDir, relativePath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(snapshot) }()
	committed := false
	deletedPath, err := repo.DeletePath(server.cfg.RepoDir, relativePath)
	if err != nil {
		return repoWriteResult{}, mapRepoMutationError(err)
	}
	defer func() {
		if retErr == nil || committed {
			return
		}
		_ = repo.RestorePath(server.cfg.RepoDir, snapshot)
	}()
	message := commitMessage
	if message == "" {
		message = defaultRepoCommitMessage("remove", deletedPath)
	}
	commitID, err := server.commitRepoPaths(deletedPath, []string{deletedPath}, message)
	if err != nil {
		return repoWriteResult{}, err
	}
	committed = true
	return server.finalizeRepoWrite(ctx, commitID, baseSyncState)
}

func (server *repoCommandServer) commitRepoPaths(primaryPath string, relativePaths []string, commitMessage string) (string, error) {
	authorName := ""
	authorEmail := ""
	if server.cfg.Git != nil {
		authorName = server.cfg.Git.AuthorName
		authorEmail = server.cfg.Git.AuthorEmail
	}
	commitID, err := repo.CommitPaths(server.cfg.RepoDir, relativePaths, commitMessage, authorName, authorEmail)
	if err != nil {
		if errors.Is(err, repo.ErrNoGitChanges) {
			return "", connect.Errorf(connect.CodeFailedPrecondition, "repo path %q did not change", primaryPath)
		}
		return "", rpcError(connect.CodeInternal, err)
	}
	return commitID, nil
}

func (server *repoCommandServer) finalizeRepoWrite(ctx context.Context, commitID string, baseSyncState store.RepoSyncState) (repoWriteResult, error) {
	result, err := server.finalizeRepoGitState(ctx, commitID, baseSyncState)
	if err != nil {
		return repoWriteResult{}, err
	}
	if err := server.refreshDeclaredServices(ctx); err != nil {
		return repoWriteResult{}, err
	}
	return result, nil
}

func (server *repoCommandServer) finalizeRepoGitState(ctx context.Context, commitID string, baseSyncState store.RepoSyncState) (repoWriteResult, error) {
	result := repoWriteResult{CommitID: commitID, SyncStatus: baseSyncState.SyncStatus, LastSuccessfulPullAt: baseSyncState.LastSuccessfulPullAt}
	if !server.hasConfiguredRemote() {
		result.SyncStatus = store.RepoSyncStatusLocalOnly
		return result, nil
	}
	if server.cfg.Git.LocalFirstEnabled() {
		baseSyncState.SyncStatus = store.RepoSyncStatusPendingSync
		if err := server.persistRepoSyncState(ctx, baseSyncState); err != nil {
			return repoWriteResult{}, rpcError(connect.CodeInternal, err)
		}
		result.SyncStatus = baseSyncState.SyncStatus
		return result, nil
	}
	branch, err := server.configuredRemoteBranch()
	if err != nil {
		return repoWriteResult{}, rpcError(connect.CodeInternal, err)
	}
	authToken, err := server.configuredGitAuthToken()
	if err != nil {
		return repoWriteResult{}, rpcError(connect.CodeInternal, err)
	}
	pushCurrentBranch := server.pushCurrentBranch
	if pushCurrentBranch == nil {
		pushCurrentBranch = repo.PushCurrentBranch
	}
	if err := pushCurrentBranch(server.cfg.RepoDir, strings.TrimSpace(server.cfg.Git.RemoteURL), branch, server.configuredGitAuthUsername(), authToken); err != nil {
		state := store.RepoSyncState{
			SyncStatus:           store.RepoSyncStatusPushFailed,
			LastSyncError:        err.Error(),
			LastSuccessfulPullAt: baseSyncState.LastSuccessfulPullAt,
		}
		if persistErr := server.persistRepoSyncState(ctx, state); persistErr != nil {
			return repoWriteResult{}, rpcError(connect.CodeInternal, persistErr)
		}
		result.SyncStatus = state.SyncStatus
		result.PushError = state.LastSyncError
		result.LastSuccessfulPullAt = state.LastSuccessfulPullAt
		return result, nil
	}
	state := store.RepoSyncState{
		SyncStatus:           store.RepoSyncStatusSynced,
		LastSyncError:        "",
		LastSuccessfulPullAt: baseSyncState.LastSuccessfulPullAt,
	}
	if err := server.persistRepoSyncState(ctx, state); err != nil {
		return repoWriteResult{}, rpcError(connect.CodeInternal, err)
	}
	result.SyncStatus = state.SyncStatus
	result.LastSuccessfulPullAt = state.LastSuccessfulPullAt
	return result, nil
}

func mapRepoMutationError(err error) error {
	switch {
	case errors.Is(err, repo.ErrRepoPathInvalid), errors.Is(err, repo.ErrRepoPathProtected):
		return rpcError(connect.CodeInvalidArgument, err)
	case errors.Is(err, repo.ErrEncryptedFileConflict):
		return rpcError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, repo.ErrRepoPathNotFound), errors.Is(err, repo.ErrRepoPathAlreadyExists), errors.Is(err, repo.ErrRepoPathNotFile), errors.Is(err, repo.ErrRepoPathNotDirectory):
		return rpcError(connect.CodeFailedPrecondition, err)
	default:
		return rpcError(connect.CodeInternal, err)
	}
}

func defaultRepoCommitMessage(action, relativePath string) string {
	return fmt.Sprintf("%s %s", action, relativePath)
}
