package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect/v2"

	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
)

type repoWriteResult struct {
	CommitID             string
	SyncStatus           string
	PushError            string
	LastSuccessfulPullAt string
}

func (w *catalogWorkspace) writeFiles(ctx context.Context, baseRevision string, paths []string, contents map[string]string, commitMessage string, createOnly bool) (repoWriteResult, error) {
	return w.write(ctx, baseRevision, paths, nil, func() (string, error) {
		return w.commitFiles(paths, contents, commitMessage, createOnly)
	})
}

func (w *catalogWorkspace) createServiceFolder(ctx context.Context, baseRevision, path, commitMessage string) (repoWriteResult, error) {
	return w.write(ctx, baseRevision, []string{path}, nil, func() (string, error) {
		paths, err := repo.CreateServiceFolder(w.cfg.RepoDir, path)
		if err != nil {
			return "", mapRepoMutationError(err)
		}
		message := commitMessage
		if message == "" {
			message = defaultRepoCommitMessage("add", path)
		}
		commitID, err := w.commitRepoPaths(path, paths, message)
		if err != nil {
			if _, rollbackErr := repo.DeletePath(w.cfg.RepoDir, path); rollbackErr != nil {
				return "", rpcError(connect.CodeInternal, errors.Join(err, rollbackErr))
			}
			return "", err
		}
		return commitID, nil
	})
}

func (w *catalogWorkspace) createDirectory(ctx context.Context, baseRevision, path, message string) (repoWriteResult, error) {
	return w.write(ctx, baseRevision, []string{path}, nil, func() (string, error) {
		return w.commitDirectory(path, message)
	})
}

func (w *catalogWorkspace) movePath(ctx context.Context, baseRevision, source, destination, message string) (repoWriteResult, error) {
	return w.write(ctx, baseRevision, []string{source, destination}, nil, func() (string, error) {
		return w.commitMove(source, destination, message)
	})
}

func (w *catalogWorkspace) deletePath(ctx context.Context, baseRevision, path, message string) (repoWriteResult, error) {
	return w.write(ctx, baseRevision, []string{path}, nil, func() (string, error) {
		return w.commitDelete(path, message)
	})
}

func (w *catalogWorkspace) write(ctx context.Context, baseRevision string, paths, owners []string, commit func() (string, error)) (repoWriteResult, error) {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	if err := ctx.Err(); err != nil {
		return repoWriteResult{}, rpcError(connect.CodeCanceled, err)
	}
	if err := w.syncRepoBeforeWrite(ctx); err != nil {
		return repoWriteResult{}, err
	}
	if err := w.verifyRepoWriteBaseRevision(baseRevision); err != nil {
		return repoWriteResult{}, err
	}
	return w.commitLocked(ctx, paths, owners, commit)
}

// Task exemptions belong to this edit only. After a successful commit, a failed push must never roll it back.
func (w *catalogWorkspace) commitLocked(ctx context.Context, paths, owners []string, commit func() (string, error)) (repoWriteResult, error) {
	if err := w.ensureCleanWorktree(); err != nil {
		return repoWriteResult{}, err
	}
	if err := w.ensureRepoPathsUnlocked(ctx, paths, owners); err != nil {
		return repoWriteResult{}, err
	}
	state, err := w.repoSyncState(ctx)
	if err != nil {
		return repoWriteResult{}, err
	}
	commitID, err := commit()
	if err != nil {
		return repoWriteResult{}, err
	}
	result, err := w.finalizeRepoGitState(ctx, commitID, state)
	if err != nil {
		return repoWriteResult{}, err
	}
	if err := w.refreshDeclaredServices(ctx); err != nil {
		return repoWriteResult{}, err
	}
	return result, nil
}

func (w *catalogWorkspace) verifyRepoWriteBaseRevision(baseRevision string) error {
	currentRevision, err := repo.CurrentRevision(w.cfg.RepoDir)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	if currentRevision != baseRevision {
		return staleRevision(baseRevision, currentRevision)
	}
	return nil
}

func (w *catalogWorkspace) ensureRepoPathsUnlocked(ctx context.Context, relativePaths, owners []string) error {
	if w.db == nil {
		return nil
	}
	services, err := repo.DiscoverServices(w.cfg.RepoDir, w.availableNodeIDs)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	for _, relativePath := range relativePaths {
		cleanPath := filepath.ToSlash(filepath.Clean(relativePath))
		for _, service := range services {
			serviceDir, err := filepath.Rel(w.cfg.RepoDir, service.Directory)
			if err != nil {
				return rpcError(connect.CodeInternal, fmt.Errorf("resolve service directory: %w", err))
			}
			serviceDir = filepath.ToSlash(filepath.Clean(serviceDir))
			if !pathHitsServiceDir(cleanPath, serviceDir) {
				continue
			}
			active, err := w.db.HasActiveServiceTask(ctx, service.Name, owners...)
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

func (w *catalogWorkspace) commitFiles(paths []string, contents map[string]string, commitMessage string, createOnly bool) (_ string, retErr error) {
	if err := repo.ValidateEncryptedFilePaths(paths); err != nil {
		return "", mapRepoMutationError(err)
	}
	dir := w.cfg.RepoDir
	previous := make(map[string]repo.FileContent, len(paths))
	for _, path := range paths {
		stored, err := storedRepoFileContent(w.cfg, path, contents[path])
		if err != nil {
			switch {
			case errors.Is(err, errSecretsNotConfigured):
				return "", rpcError(connect.CodeFailedPrecondition, err)
			case errors.Is(err, errInvalidEncryptedPath):
				return "", rpcError(connect.CodeInvalidArgument, err)
			default:
				return "", rpcError(connect.CodeInternal, err)
			}
		}
		contents[path] = stored
		if !createOnly {
			file, err := repo.ReadFile(dir, path)
			if err == nil {
				previous[path] = file
			} else if !errors.Is(err, repo.ErrRepoPathNotFound) {
				return "", mapRepoMutationError(err)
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
			return "", mapRepoMutationError(err)
		}
		written = i + 1
	}
	commitID, err := w.commitRepoPaths(paths[0], paths, commitMessage)
	if err != nil {
		return "", err
	}
	committed = true
	return commitID, nil
}

func (w *catalogWorkspace) commitDirectory(relativePath, commitMessage string) (string, error) {
	snapshot, err := repo.CapturePath(w.cfg.RepoDir, relativePath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(snapshot) }()
	createdPath, err := repo.CreateDirectory(w.cfg.RepoDir, relativePath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	message := commitMessage
	if message == "" {
		message = defaultRepoCommitMessage("add", createdPath)
	}
	commitID, err := w.commitRepoPaths(createdPath, []string{createdPath}, message)
	if err != nil {
		err = errors.Join(err, repo.RestorePath(w.cfg.RepoDir, snapshot))
	}
	return commitID, err
}

func (w *catalogWorkspace) commitMove(sourcePath, destinationPath, commitMessage string) (string, error) {
	sourceSnapshot, err := repo.CapturePath(w.cfg.RepoDir, sourcePath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(sourceSnapshot) }()
	destinationSnapshot, err := repo.CapturePath(w.cfg.RepoDir, destinationPath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(destinationSnapshot) }()
	movedSource, movedDestination, err := repo.MovePath(w.cfg.RepoDir, sourcePath, destinationPath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	message := commitMessage
	if message == "" {
		message = fmt.Sprintf("move %s to %s", movedSource, movedDestination)
	}
	commitID, err := w.commitRepoPaths(movedDestination, []string{movedSource, movedDestination}, message)
	if err != nil {
		err = errors.Join(err, repo.RestorePath(w.cfg.RepoDir, destinationSnapshot), repo.RestorePath(w.cfg.RepoDir, sourceSnapshot))
	}
	return commitID, err
}

func (w *catalogWorkspace) commitDelete(relativePath, commitMessage string) (string, error) {
	snapshot, err := repo.CapturePath(w.cfg.RepoDir, relativePath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	defer func() { _ = repo.CleanupPathSnapshot(snapshot) }()
	deletedPath, err := repo.DeletePath(w.cfg.RepoDir, relativePath)
	if err != nil {
		return "", mapRepoMutationError(err)
	}
	message := commitMessage
	if message == "" {
		message = defaultRepoCommitMessage("remove", deletedPath)
	}
	commitID, err := w.commitRepoPaths(deletedPath, []string{deletedPath}, message)
	if err != nil {
		err = errors.Join(err, repo.RestorePath(w.cfg.RepoDir, snapshot))
	}
	return commitID, err
}

func (w *catalogWorkspace) commitRepoPaths(primaryPath string, relativePaths []string, commitMessage string) (string, error) {
	authorName := ""
	authorEmail := ""
	if w.cfg.Git != nil {
		authorName = w.cfg.Git.AuthorName
		authorEmail = w.cfg.Git.AuthorEmail
	}
	commitID, err := repo.CommitPaths(w.cfg.RepoDir, relativePaths, commitMessage, authorName, authorEmail)
	if err != nil {
		if errors.Is(err, repo.ErrNoGitChanges) {
			return "", connect.Errorf(connect.CodeFailedPrecondition, "repo path %q did not change", primaryPath)
		}
		return "", rpcError(connect.CodeInternal, err)
	}
	return commitID, nil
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
