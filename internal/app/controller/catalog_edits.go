package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

var errImageUpdatesAlreadyApplied = errors.New("image updates are already applied")

func (w *catalogWorkspace) applyPlannedServiceImageUpdates(ctx context.Context, service repo.Service, planned []task.ImageUpdate, baseRevision, commitMessage string, allowAlreadyApplied bool, owners ...string) (*repoWriteResult, error) {
	serviceDir, err := filepath.Rel(w.cfg.RepoDir, service.Directory)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	paths := make([]string, 0, len(planned))
	seenPaths := make(map[string]struct{}, len(planned))
	values := make([]string, len(planned))
	for i, update := range planned {
		image := service.Meta.Update.Images[update.ImageName]
		if repo.ImageUpdateCurrentFile(image.Current) == "" {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "image update %q is not repo-backed", update.ImageName)
		}
		// The registry may stall. The write rechecks HEAD after digest resolution.
		values[i] = update.Tag
		if effectiveDigestPin(w.cfg, service.Meta.Update, image) {
			digest := update.Digest
			if digest == "" {
				digest, err = inspectControllerRemoteImageDigest(ctx, image.Image+":"+update.Tag)
				if err != nil {
					return nil, rpcError(connect.CodeFailedPrecondition, err)
				}
			}
			values[i] += "@" + digest
		}
		path := filepath.ToSlash(filepath.Join(serviceDir, repo.ImageUpdateCurrentFile(image.Current)))
		if _, exists := seenPaths[path]; !exists {
			seenPaths[path] = struct{}{}
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	result, err := w.write(ctx, baseRevision, paths, owners, func() (string, error) {
		contents := make(map[string]string, len(paths))
		for _, path := range paths {
			file, err := repo.ReadFile(w.cfg.RepoDir, path)
			if err != nil {
				return "", mapRepoMutationError(err)
			}
			content, err := repoFileContent(w.cfg, path, file.Content)
			if err != nil {
				return "", rpcError(connect.CodeFailedPrecondition, err)
			}
			contents[path] = content
		}
		changed := false
		for i, update := range planned {
			image := service.Meta.Update.Images[update.ImageName]
			path := filepath.ToSlash(filepath.Join(serviceDir, repo.ImageUpdateCurrentFile(image.Current)))
			updatedContent, err := applyImageCurrentUpdate(contents[path], image.Current, image.Image, values[i])
			if err != nil {
				return "", rpcError(connect.CodeFailedPrecondition, fmt.Errorf("update image %q: %w", update.ImageName, err))
			}
			changed = changed || updatedContent != contents[path]
			contents[path] = updatedContent
		}
		if !changed {
			return "", errImageUpdatesAlreadyApplied
		}
		return w.commitFiles(paths, contents, strings.TrimSpace(commitMessage), false)
	})
	if err != nil {
		if allowAlreadyApplied && errors.Is(err, errImageUpdatesAlreadyApplied) {
			return &repoWriteResult{}, nil
		}
		if errors.Is(err, errImageUpdatesAlreadyApplied) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, err
	}
	return &result, nil
}

func (w *catalogWorkspace) persistMigratedTargetNodes(ctx context.Context, record task.Attempt, p task.Plan) error {
	if w == nil {
		return errors.New("catalog workspace is not configured")
	}
	w.worktree.Lock()
	defer w.worktree.Unlock()
	if err := w.syncRepoBeforeWrite(ctx); err != nil {
		return err
	}
	// A migration can span unrelated commits; only the service fingerprint must still match.
	revision, final, err := migrationRevision(ctx, w.cfg, p, true)
	if err != nil {
		return err
	}
	path := filepath.Join(p.ServiceDir, repo.MetaFileName)
	paths := []string{path}
	result, err := w.commitLocked(ctx, paths, []string{record.TaskID}, func() (string, error) {
		if final {
			// A publication retry must repush the existing commit, not rewrite the metadata.
			return revision, nil
		}
		candidate, err := migrationCandidate(ctx, w.cfg, revision, p)
		if err != nil {
			return "", err
		}
		if err := w.verifyRepoWriteBaseRevision(revision); err != nil {
			return "", err
		}
		message := fmt.Sprintf("migrate %s from %s to %s", record.ServiceName, p.SourceNodeID, p.TargetNodeID)
		return w.commitFiles(paths, map[string]string{path: candidate.Metadata}, message, false)
	})
	if err != nil {
		return err
	}
	fp, err := serviceFingerprint(ctx, w.cfg, result.CommitID, p.ServiceDir)
	if err != nil {
		return err
	}
	if fp != p.Fingerprint {
		return errors.New("committed metadata differs from the deployed target")
	}
	if err := w.db.ConfirmMigrationInstall(ctx, record, result.CommitID, fp, result.PushError == ""); err != nil {
		return err
	}
	if result.PushError != "" {
		return errors.New("migration committed locally but push failed; retry publication")
	}
	return nil
}
