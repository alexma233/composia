package controller

import (
	"context"
	"errors"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

// Git lock identity must survive configuration reloads and changes to local-first mode.
type workspaceState struct {
	worktree, syncMu, fetchMu sync.Mutex
	nodes                     map[string]struct{}
}

type catalogWorkspace struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}

	*workspaceState
	gitCtx            context.Context
	cancelGit         context.CancelFunc
	pushCurrentBranch func(repoDir, remoteURL, branch, authUsername, authToken string) error
}

func newCatalogWorkspace(db *store.DB, cfg *config.ControllerConfig) *catalogWorkspace {
	nodes := configuredNodeIDs(cfg)
	gitCtx, cancel := context.WithCancel(context.Background())
	return &catalogWorkspace{db: db, cfg: cfg, gitCtx: gitCtx, cancelGit: cancel, availableNodeIDs: nodes, workspaceState: &workspaceState{nodes: nodes}}
}

// Admission must see the same worktree from service discovery through the task reservation.
func (w *catalogWorkspace) beginRead() func() {
	w.worktree.Lock()
	return w.worktree.Unlock
}

type catalogHead struct {
	revision string
	branch   string
	clean    bool
	state    store.RepoSyncState
}

func (w *catalogWorkspace) head(ctx context.Context) (catalogHead, error) {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	return w.headLocked(ctx)
}

func (w *catalogWorkspace) headLocked(ctx context.Context) (catalogHead, error) {
	headRevision, err := repo.CurrentRevision(w.cfg.RepoDir)
	if err != nil {
		return catalogHead{}, rpcError(connect.CodeInternal, err)
	}
	branch, err := repo.CurrentBranch(w.cfg.RepoDir)
	if err != nil {
		return catalogHead{}, rpcError(connect.CodeInternal, err)
	}
	cleanWorktree, err := repo.IsCleanWorkingTree(w.cfg.RepoDir)
	if err != nil {
		return catalogHead{}, rpcError(connect.CodeInternal, err)
	}
	syncState, err := w.repoSyncState(ctx)
	if err != nil {
		return catalogHead{}, rpcError(connect.CodeInternal, err)
	}
	return catalogHead{revision: headRevision, branch: branch, clean: cleanWorktree, state: syncState}, nil
}

func (w *catalogWorkspace) listFiles(path string, recursive bool) ([]repo.FileEntry, error) {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	return repo.ListFiles(w.cfg.RepoDir, path, recursive)
}

func (w *catalogWorkspace) readFile(path string) (repo.FileContent, error) {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	file, err := repo.ReadFile(w.cfg.RepoDir, path)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrRepoPathInvalid):
			return repo.FileContent{}, rpcError(connect.CodeInvalidArgument, err)
		case errors.Is(err, repo.ErrRepoPathNotFound), errors.Is(err, repo.ErrRepoPathNotFile):
			return repo.FileContent{}, rpcError(connect.CodeNotFound, err)
		default:
			return repo.FileContent{}, rpcError(connect.CodeInternal, err)
		}
	}
	content, err := repoFileContent(w.cfg, file.Path, file.Content)
	if err != nil {
		if errors.Is(err, errSecretsNotConfigured) {
			return repo.FileContent{}, rpcError(connect.CodeFailedPrecondition, err)
		}
		if errors.Is(err, errInvalidEncryptedPath) {
			return repo.FileContent{}, rpcError(connect.CodeInvalidArgument, err)
		}
		return repo.FileContent{}, rpcError(connect.CodeDataLoss, err)
	}
	return repo.FileContent{Path: file.Path, Content: content, Size: int64(len(content))}, nil
}

func (w *catalogWorkspace) listCommits(cursor string, limit uint32) ([]repo.CommitSummary, string, error) {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	return repo.ListCommits(w.cfg.RepoDir, cursor, limit)
}

func (w *catalogWorkspace) validate() []repo.ValidationError {
	w.worktree.Lock()
	defer w.worktree.Unlock()
	return repo.ValidateRepo(w.cfg.RepoDir, w.availableNodeIDs)
}

func (w *catalogWorkspace) hasConfiguredRemote() bool {
	return w.cfg != nil && w.cfg.Git != nil && strings.TrimSpace(w.cfg.Git.RemoteURL) != ""
}

func (w *catalogWorkspace) repoSyncState(ctx context.Context) (store.RepoSyncState, error) {
	if !w.hasConfiguredRemote() {
		return store.RepoSyncState{SyncStatus: store.RepoSyncStatusLocalOnly}, nil
	}
	if w.db == nil {
		return store.RepoSyncState{SyncStatus: store.RepoSyncStatusUnknown}, nil
	}
	state, err := w.db.GetRepoSyncState(ctx)
	if err != nil {
		return store.RepoSyncState{}, err
	}
	if state.SyncStatus == "" {
		state.SyncStatus = store.RepoSyncStatusUnknown
	}
	return state, nil
}

var errDirtyWorktree = errors.New("repo working tree is not clean")

func (w *catalogWorkspace) ensureCleanWorktree() error {
	cleanWorktree, err := repo.IsCleanWorkingTree(w.cfg.RepoDir)
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	if !cleanWorktree {
		return rpcError(connect.CodeFailedPrecondition, errDirtyWorktree)
	}
	return nil
}

func (w *catalogWorkspace) refreshDeclaredServices(ctx context.Context) error {
	if w.db == nil {
		return nil
	}
	if err := refreshDeclaredServices(ctx, w.db, w.cfg, w.nodes); err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	return nil
}
