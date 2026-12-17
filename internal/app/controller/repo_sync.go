package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func (w *catalogWorkspace) syncRepo(ctx context.Context) (catalogHead, error) {
	if !w.hasConfiguredRemote() {
		return catalogHead{}, connect.NewError(connect.CodeFailedPrecondition, "repo remote sync is not configured")
	}
	localFirst := w.cfg.Git.LocalFirstEnabled()
	if localFirst {
		if _, _, err := w.syncLocalFirstRepo(ctx); err != nil {
			return catalogHead{}, err
		}
	}

	w.worktree.Lock()
	defer w.worktree.Unlock()
	if !localFirst {
		if _, err := w.pullLocked(ctx, false); err != nil {
			return catalogHead{}, err
		}
		if err := w.refreshDeclaredServices(ctx); err != nil {
			return catalogHead{}, err
		}
	}
	return w.headLocked(ctx)
}

func (w *catalogWorkspace) autoPull(ctx context.Context) (previousRevision, pulledRevision string, err error) {
	if w.cfg.Git.LocalFirstEnabled() {
		return w.syncLocalFirstRepo(ctx)
	}
	w.worktree.Lock()
	defer w.worktree.Unlock()
	previousRevision, _ = repo.CurrentRevision(w.cfg.RepoDir)
	_, err = w.pullLocked(ctx, true)
	pulledRevision, _ = repo.CurrentRevision(w.cfg.RepoDir)
	if previousRevision != "" && pulledRevision != "" && previousRevision != pulledRevision {
		err = errors.Join(err, w.refreshDeclaredServices(ctx))
	}
	return previousRevision, pulledRevision, err
}

func (w *catalogWorkspace) configuredRemoteBranch() (string, error) {
	if w.cfg != nil && w.cfg.Git != nil && strings.TrimSpace(w.cfg.Git.Branch) != "" {
		return strings.TrimSpace(w.cfg.Git.Branch), nil
	}
	branch, err := repo.CurrentBranch(w.cfg.RepoDir)
	if err != nil {
		return "", err
	}
	if branch == "" {
		return "", errors.New("cannot determine repo branch for remote sync")
	}
	return branch, nil
}

func (w *catalogWorkspace) gitAuth() (username, token string) {
	auth := w.cfg.Git.Auth
	if auth == nil {
		return "", ""
	}
	return strings.TrimSpace(auth.Username), strings.TrimSpace(auth.Token)
}

func (w *catalogWorkspace) syncRepoBeforeWrite(ctx context.Context) error {
	if err := w.gitCtx.Err(); err != nil {
		return rpcError(connect.CodeFailedPrecondition, errControllerConfigChanged)
	}
	if !w.hasConfiguredRemote() || w.cfg.Git.LocalFirstEnabled() {
		return nil
	}
	_, err := w.pullLocked(ctx, false)
	return err
}

func (w *catalogWorkspace) persistRepoSyncState(ctx context.Context, state store.RepoSyncState) error {
	if err := w.gitCtx.Err(); err != nil {
		return errControllerConfigChanged
	}
	if w.db == nil {
		return nil
	}
	return w.db.UpsertRepoSyncState(ctx, state)
}

// Both sync modes use the same Git FETCH_HEAD, including across a config swap.
func (w *catalogWorkspace) fetch(ctx context.Context, branch string) (string, error) {
	w.fetchMu.Lock()
	defer w.fetchMu.Unlock()
	user, token := w.gitAuth()
	return repo.FetchRevision(ctx, w.cfg.RepoDir, strings.TrimSpace(w.cfg.Git.RemoteURL), branch, user, token)
}

func (w *catalogWorkspace) pullLocked(ctx context.Context, periodic bool) (store.RepoSyncState, error) {
	if w.gitCtx.Err() != nil {
		return store.RepoSyncState{}, errControllerConfigChanged
	}
	if !w.hasConfiguredRemote() {
		return store.RepoSyncState{SyncStatus: store.RepoSyncStatusLocalOnly}, connect.NewError(connect.CodeFailedPrecondition, "repo remote sync is not configured")
	}
	if err := w.ensureCleanWorktree(); err != nil {
		if periodic && errors.Is(err, errDirtyWorktree) {
			return store.RepoSyncState{SyncStatus: store.RepoSyncStatusLocalOnly}, nil
		}
		return store.RepoSyncState{}, err
	}
	branch, err := w.configuredRemoteBranch()
	if err != nil {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	previousState, err := w.repoSyncState(ctx)
	if err != nil && !periodic {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	pulledAt := time.Now().UTC().Format(time.RFC3339)
	revision, err := w.fetch(ctx, branch)
	if err == nil {
		err = repo.FastForwardRevision(w.cfg.RepoDir, revision)
	}
	if err != nil {
		state := store.RepoSyncState{
			SyncStatus:           store.RepoSyncStatusPullFailed,
			LastSyncError:        err.Error(),
			LastSuccessfulPullAt: previousState.LastSuccessfulPullAt,
		}
		if persistErr := w.persistRepoSyncState(ctx, state); persistErr != nil {
			return store.RepoSyncState{}, rpcError(connect.CodeInternal, persistErr)
		}
		return state, rpcError(connect.CodeFailedPrecondition, err)
	}
	state := store.RepoSyncState{
		SyncStatus:           store.RepoSyncStatusSynced,
		LastSyncError:        "",
		LastSuccessfulPullAt: pulledAt,
	}
	if err := w.persistRepoSyncState(ctx, state); err != nil {
		return store.RepoSyncState{}, rpcError(connect.CodeInternal, err)
	}
	return state, nil
}

func (w *catalogWorkspace) syncLocalFirstRepo(ctx context.Context) (previousRevision, pulledRevision string, retErr error) {
	// Serialize complete local-first syncs without excluding local writes.
	w.syncMu.Lock()
	defer w.syncMu.Unlock()
	if w.gitCtx.Err() != nil {
		return "", "", errControllerConfigChanged
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(w.gitCtx, cancel)
	defer func() { stop(); cancel() }()
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	branch, err := w.configuredRemoteBranch()
	if err != nil {
		return "", "", err
	}
	authUsername, authToken := w.gitAuth()
	remoteURL := strings.TrimSpace(w.cfg.Git.RemoteURL)
	fetchedRevision, err := w.fetch(ctx, branch)
	if err != nil {
		return "", "", w.recordRepoSyncFailure(ctx, store.RepoSyncStatusPullFailed, "", err)
	}
	pulledAt := time.Now().UTC().Format(time.RFC3339)
	previousRevision, pulledRevision, err = w.applyFetchedRevision(ctx, fetchedRevision)
	if err != nil {
		return previousRevision, pulledRevision, w.recordRepoSyncFailure(ctx, store.RepoSyncStatusPullFailed, "", err)
	}
	if w.gitCtx.Err() != nil {
		return previousRevision, pulledRevision, errControllerConfigChanged
	}
	// Pin the pushed commit: local writes may advance HEAD while the network stalls.
	if err := repo.PushRevision(ctx, w.cfg.RepoDir, remoteURL, branch, pulledRevision, authUsername, authToken); err != nil {
		return previousRevision, pulledRevision, w.recordRepoSyncFailure(ctx, store.RepoSyncStatusPushFailed, pulledAt, err)
	}
	w.worktree.Lock()
	defer w.worktree.Unlock()
	currentRevision, err := repo.CurrentRevision(w.cfg.RepoDir)
	if err != nil {
		return previousRevision, pulledRevision, err
	}
	state := store.RepoSyncState{SyncStatus: store.RepoSyncStatusSynced, LastSuccessfulPullAt: pulledAt}
	if currentRevision != pulledRevision {
		state.SyncStatus = store.RepoSyncStatusPendingSync
	}
	return previousRevision, pulledRevision, w.persistRepoSyncState(ctx, state)
}

func (w *catalogWorkspace) applyFetchedRevision(ctx context.Context, revision string) (previousRevision, pulledRevision string, retErr error) {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if w.gitCtx.Err() != nil {
		return "", "", errControllerConfigChanged
	}
	if err := w.ensureCleanWorktree(); err != nil {
		return "", "", err
	}
	previousRevision, err := repo.CurrentRevision(w.cfg.RepoDir)
	if err != nil {
		return "", "", err
	}
	if err := repo.FastForwardRevision(w.cfg.RepoDir, revision); err != nil {
		return previousRevision, "", rpcError(connect.CodeFailedPrecondition, fmt.Errorf("repo sync requires manual reconciliation: %w", err))
	}
	pulledRevision, err = repo.CurrentRevision(w.cfg.RepoDir)
	if err != nil {
		return previousRevision, "", err
	}
	return previousRevision, pulledRevision, w.refreshDeclaredServices(ctx)
}

func (w *catalogWorkspace) recordRepoSyncFailure(ctx context.Context, status, pulledAt string, syncErr error) error {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	state, err := w.repoSyncState(ctx)
	if err != nil {
		return err
	}
	state.SyncStatus = status
	state.LastSyncError = syncErr.Error()
	if pulledAt != "" {
		state.LastSuccessfulPullAt = pulledAt
	}
	if err := w.persistRepoSyncState(ctx, state); err != nil {
		return err
	}
	return syncErr
}

func (w *catalogWorkspace) finalizeRepoGitState(ctx context.Context, commitID string, baseSyncState store.RepoSyncState) (repoWriteResult, error) {
	result := repoWriteResult{CommitID: commitID, SyncStatus: baseSyncState.SyncStatus, LastSuccessfulPullAt: baseSyncState.LastSuccessfulPullAt}
	if !w.hasConfiguredRemote() {
		result.SyncStatus = store.RepoSyncStatusLocalOnly
		return result, nil
	}
	if w.cfg.Git.LocalFirstEnabled() {
		baseSyncState.SyncStatus = store.RepoSyncStatusPendingSync
		if err := w.persistRepoSyncState(ctx, baseSyncState); err != nil {
			return repoWriteResult{}, rpcError(connect.CodeInternal, err)
		}
		result.SyncStatus = baseSyncState.SyncStatus
		return result, nil
	}
	branch, err := w.configuredRemoteBranch()
	if err != nil {
		return repoWriteResult{}, rpcError(connect.CodeInternal, err)
	}
	authUsername, authToken := w.gitAuth()
	pushCurrentBranch := w.pushCurrentBranch
	if pushCurrentBranch == nil {
		pushCurrentBranch = repo.PushCurrentBranch
	}
	if err := pushCurrentBranch(w.cfg.RepoDir, strings.TrimSpace(w.cfg.Git.RemoteURL), branch, authUsername, authToken); err != nil {
		state := store.RepoSyncState{
			SyncStatus:           store.RepoSyncStatusPushFailed,
			LastSyncError:        err.Error(),
			LastSuccessfulPullAt: baseSyncState.LastSuccessfulPullAt,
		}
		if persistErr := w.persistRepoSyncState(ctx, state); persistErr != nil {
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
	if err := w.persistRepoSyncState(ctx, state); err != nil {
		return repoWriteResult{}, rpcError(connect.CodeInternal, err)
	}
	result.SyncStatus = state.SyncStatus
	result.LastSuccessfulPullAt = state.LastSuccessfulPullAt
	return result, nil
}
