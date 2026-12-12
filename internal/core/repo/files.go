package repo

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	securejoin "github.com/cyphar/filepath-securejoin"
	filecopy "github.com/otiai10/copy"
)

var (
	ErrRepoPathNotFound      = errors.New("repo path not found")
	ErrRepoPathInvalid       = errors.New("repo path is invalid")
	ErrRepoPathNotDirectory  = errors.New("repo path is not a directory")
	ErrRepoPathNotFile       = errors.New("repo path is not a file")
	ErrRepoPathProtected     = errors.New("repo path is protected")
	ErrRepoPathAlreadyExists = errors.New("repo path already exists")
)

type FileEntry struct {
	Path  string
	Name  string
	IsDir bool
	Size  int64
}

type FileContent struct {
	Path    string
	Content string
	Size    int64
}

type PathSnapshot struct {
	RelativePath string
	Exists       bool
	TempDir      string
}

func ListFiles(repoDir, relativePath string, recursive bool) ([]FileEntry, error) {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, relativePath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrRepoPathNotFound
		}
		return nil, fmt.Errorf("stat repo path %q: %w", normalizedPath, err)
	}
	if !info.IsDir() {
		return nil, ErrRepoPathNotDirectory
	}
	if recursive {
		return listFilesRecursive(absPath, normalizedPath)
	}
	return listFilesOneLevel(absPath, normalizedPath)
}

func listFilesOneLevel(absPath, normalizedPath string) ([]FileEntry, error) {
	entries, err := os.ReadDir(absPath)
	if err != nil {
		return nil, fmt.Errorf("read repo directory %q: %w", normalizedPath, err)
	}

	items := make([]FileEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() == gitDirName {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("read repo entry info for %q: %w", entry.Name(), err)
		}
		entryPath := entry.Name()
		if normalizedPath != "" {
			entryPath = filepath.Join(normalizedPath, entry.Name())
		}
		items = append(items, FileEntry{
			Path:  filepath.ToSlash(entryPath),
			Name:  entry.Name(),
			IsDir: entry.IsDir(),
			Size:  info.Size(),
		})
	}

	sort.Slice(items, func(left, right int) bool {
		if items[left].IsDir != items[right].IsDir {
			return items[left].IsDir
		}
		return items[left].Name < items[right].Name
	})
	return items, nil
}

func listFilesRecursive(absPath, normalizedPath string) ([]FileEntry, error) {
	items := make([]FileEntry, 0)
	err := filepath.WalkDir(absPath, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == absPath {
			return nil
		}
		if entry.Name() == gitDirName {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		relPath, err := filepath.Rel(absPath, path)
		if err != nil {
			return fmt.Errorf("resolve repo path under %q: %w", normalizedPath, err)
		}
		entryPath := filepath.ToSlash(relPath)
		if normalizedPath != "" {
			entryPath = filepath.ToSlash(filepath.Join(normalizedPath, relPath))
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("read repo entry info for %q: %w", entryPath, err)
		}
		items = append(items, FileEntry{
			Path:  entryPath,
			Name:  entry.Name(),
			IsDir: entry.IsDir(),
			Size:  info.Size(),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk repo directory %q: %w", normalizedPath, err)
	}

	sort.Slice(items, func(left, right int) bool {
		leftDepth := pathDepth(items[left].Path)
		rightDepth := pathDepth(items[right].Path)
		if leftDepth != rightDepth {
			return leftDepth < rightDepth
		}
		leftParent := filepath.ToSlash(filepath.Dir(items[left].Path))
		rightParent := filepath.ToSlash(filepath.Dir(items[right].Path))
		if leftParent != rightParent {
			return leftParent < rightParent
		}
		if items[left].IsDir != items[right].IsDir {
			return items[left].IsDir
		}
		return items[left].Name < items[right].Name
	})
	return items, nil
}

func pathDepth(path string) int {
	if path == "" {
		return 0
	}
	return strings.Count(path, "/") + 1
}

func ReadFile(repoDir, relativePath string) (FileContent, error) {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, relativePath)
	if err != nil {
		return FileContent{}, err
	}
	if err := CheckNoSymlinks(repoDir, normalizedPath); err != nil {
		return FileContent{}, err
	}

	info, err := os.Lstat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return FileContent{}, ErrRepoPathNotFound
		}
		return FileContent{}, fmt.Errorf("stat repo file %q: %w", normalizedPath, err)
	}
	if info.IsDir() {
		return FileContent{}, ErrRepoPathNotFile
	}

	content, err := os.ReadFile(absPath) //nolint:gosec
	if err != nil {
		return FileContent{}, fmt.Errorf("read repo file %q: %w", normalizedPath, err)
	}
	return FileContent{
		Path:    filepath.ToSlash(normalizedPath),
		Content: string(content),
		Size:    info.Size(),
	}, nil
}

func WriteFile(repoDir, relativePath, content string) (string, error) {
	return writeRepoFile(repoDir, relativePath, content, false, nil)
}

func CreateFile(repoDir, relativePath, content string) (string, error) {
	return writeRepoFile(repoDir, relativePath, content, true, nil)
}

func CreateFileTrackingParents(repoDir, relativePath, content string, createdDirs *[]string) (string, error) {
	return writeRepoFile(repoDir, relativePath, content, true, createdDirs)
}

func writeRepoFile(repoDir, relativePath, content string, createOnly bool, createdDirs *[]string) (string, error) {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, relativePath)
	if err != nil {
		return "", err
	}
	if normalizedPath == "" {
		return "", ErrRepoPathInvalid
	}
	if normalizedPath == gitDirName || strings.HasPrefix(normalizedPath, gitDirName+"/") {
		return "", ErrRepoPathProtected
	}
	if HasEncryptedParent(normalizedPath) || (IsEncryptedFilePath(normalizedPath) && !IsValidEncryptedFilePath(normalizedPath)) {
		return "", ErrRepoPathInvalid
	}
	if err := rejectEncryptedFileConflict(repoDir, normalizedPath); err != nil {
		return "", err
	}
	if err := CheckNoSymlinks(repoDir, normalizedPath); err != nil {
		return "", err
	}
	if err := ensureFileParent(filepath.Dir(absPath), createdDirs); err != nil {
		return "", fmt.Errorf("create repo parent directory for %q: %w", normalizedPath, err)
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if createOnly {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	file, err := os.OpenFile(absPath, flags, 0o644) //nolint:gosec
	if err != nil {
		if createOnly && errors.Is(err, os.ErrExist) {
			return "", ErrRepoPathAlreadyExists
		}
		return "", fmt.Errorf("write repo file %q: %w", normalizedPath, err)
	}
	_, writeErr := file.WriteString(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		if createOnly {
			err = errors.Join(err, os.Remove(absPath))
		}
		return "", fmt.Errorf("write repo file %q: %w", normalizedPath, err)
	}
	return filepath.ToSlash(normalizedPath), nil
}

func ensureFileParent(dir string, created *[]string) error {
	if created == nil {
		return os.MkdirAll(dir, 0o750)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := ensureFileParent(filepath.Dir(dir), created); err != nil {
		return err
	}
	// Only a successful mkdir gives this transaction ownership of the directory.
	if err := os.Mkdir(dir, 0o750); err != nil {
		return err
	}
	*created = append(*created, dir)
	return nil
}

func CreateDirectory(repoDir, relativePath string) (string, error) {
	createdPath, err := createDirectory(repoDir, relativePath)
	if err != nil {
		return "", err
	}
	placeholderPath := filepath.Join(repoDir, filepath.FromSlash(createdPath), ".gitkeep")
	if err := os.WriteFile(placeholderPath, nil, 0o600); err != nil {
		return "", errors.Join(err, os.RemoveAll(filepath.Dir(placeholderPath)))
	}
	return createdPath, nil
}

func CreateServiceFolder(repoDir, relativePath string) ([]string, error) {
	normalizedPath, err := NormalizePath(relativePath)
	if err != nil || normalizedPath == "" || strings.Contains(normalizedPath, "/") {
		return nil, ErrRepoPathInvalid
	}
	folder, err := createDirectory(repoDir, normalizedPath)
	if err != nil {
		return nil, err
	}
	paths := []string{folder + "/docker-compose.yaml", folder + "/" + MetaFileName}
	for _, path := range paths {
		if _, err := CreateFile(repoDir, path, ""); err != nil {
			return nil, errors.Join(err, os.RemoveAll(filepath.Join(repoDir, folder)))
		}
	}
	return paths, nil
}

func createDirectory(repoDir, relativePath string) (string, error) {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, relativePath)
	if err != nil {
		return "", err
	}
	if normalizedPath == "" {
		return "", ErrRepoPathInvalid
	}
	if normalizedPath == gitDirName || strings.HasPrefix(normalizedPath, gitDirName+"/") {
		return "", ErrRepoPathProtected
	}
	if HasEncryptedParent(normalizedPath) || IsEncryptedFilePath(normalizedPath) {
		return "", ErrRepoPathInvalid
	}
	if err := rejectEncryptedFileConflict(repoDir, normalizedPath); err != nil {
		return "", err
	}
	if err := CheckNoSymlinks(repoDir, normalizedPath); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o750); err != nil {
		return "", fmt.Errorf("create repo parent directory for %q: %w", normalizedPath, err)
	}
	if err := os.Mkdir(absPath, 0o750); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrRepoPathAlreadyExists
		}
		return "", fmt.Errorf("create repo directory %q: %w", normalizedPath, err)
	}
	return filepath.ToSlash(normalizedPath), nil
}

func DeletePath(repoDir, relativePath string) (string, error) {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, relativePath)
	if err != nil {
		return "", err
	}
	if normalizedPath == "" {
		return "", ErrRepoPathInvalid
	}
	if normalizedPath == gitDirName || strings.HasPrefix(normalizedPath, gitDirName+"/") {
		return "", ErrRepoPathProtected
	}
	if err := CheckNoSymlinks(repoDir, normalizedPath); err != nil {
		return "", err
	}
	if _, err := os.Lstat(absPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrRepoPathNotFound
		}
		return "", fmt.Errorf("stat repo path %q: %w", normalizedPath, err)
	}
	if err := os.RemoveAll(absPath); err != nil {
		return "", fmt.Errorf("delete repo path %q: %w", normalizedPath, err)
	}
	return filepath.ToSlash(normalizedPath), nil
}

func MovePath(repoDir, sourcePath, destinationPath string) (string, string, error) {
	absSourcePath, normalizedSourcePath, err := resolveRepoPath(repoDir, sourcePath)
	if err != nil {
		return "", "", err
	}
	absDestinationPath, normalizedDestinationPath, err := resolveRepoPath(repoDir, destinationPath)
	if err != nil {
		return "", "", err
	}
	if normalizedSourcePath == "" || normalizedDestinationPath == "" {
		return "", "", ErrRepoPathInvalid
	}
	if normalizedSourcePath == normalizedDestinationPath {
		return "", "", ErrRepoPathInvalid
	}
	for _, pathValue := range []string{normalizedSourcePath, normalizedDestinationPath} {
		if pathValue == ".git" || strings.HasPrefix(pathValue, ".git/") {
			return "", "", ErrRepoPathProtected
		}
		if HasEncryptedParent(pathValue) || (IsEncryptedFilePath(pathValue) && !IsValidEncryptedFilePath(pathValue)) {
			return "", "", ErrRepoPathInvalid
		}
	}
	if err := CheckNoSymlinks(repoDir, normalizedSourcePath); err != nil {
		return "", "", err
	}
	if err := CheckNoSymlinks(repoDir, normalizedDestinationPath); err != nil {
		return "", "", err
	}
	info, err := os.Lstat(absSourcePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", ErrRepoPathNotFound
		}
		return "", "", fmt.Errorf("stat repo source path %q: %w", normalizedSourcePath, err)
	}
	if info.IsDir() && (IsEncryptedFilePath(normalizedSourcePath) || IsEncryptedFilePath(normalizedDestinationPath)) {
		return "", "", ErrRepoPathInvalid
	}
	if _, err := os.Lstat(absDestinationPath); err == nil {
		return "", "", ErrRepoPathAlreadyExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", fmt.Errorf("stat repo destination path %q: %w", normalizedDestinationPath, err)
	}
	if err := rejectEncryptedMoveConflict(repoDir, normalizedSourcePath, normalizedDestinationPath); err != nil {
		return "", "", err
	}
	if info.IsDir() && strings.HasPrefix(normalizedDestinationPath+"/", normalizedSourcePath+"/") {
		return "", "", ErrRepoPathInvalid
	}
	if err := os.MkdirAll(filepath.Dir(absDestinationPath), 0o750); err != nil {
		return "", "", fmt.Errorf("create repo destination parent for %q: %w", normalizedDestinationPath, err)
	}
	if err := os.Rename(absSourcePath, absDestinationPath); err != nil {
		return "", "", fmt.Errorf("move repo path %q to %q: %w", normalizedSourcePath, normalizedDestinationPath, err)
	}
	return filepath.ToSlash(normalizedSourcePath), filepath.ToSlash(normalizedDestinationPath), nil
}

func rejectEncryptedFileConflict(repoDir, relativePath string) error {
	if !IsValidEncryptedFilePath(relativePath) && !isPlainRuntimePath(relativePath) {
		return nil
	}
	conflicts := []string{encryptedSiblingPath(relativePath)}
	if !IsEncryptedFilePath(relativePath) {
		for parent := filepath.Dir(relativePath); parent != "." && parent != string(filepath.Separator); parent = filepath.Dir(parent) {
			conflicts = append(conflicts, parent+encryptedFileSuffix)
		}
	}
	for _, conflict := range conflicts {
		if conflict == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(repoDir, filepath.FromSlash(conflict))); err == nil {
			return fmt.Errorf("%w: %q and %q", ErrEncryptedFileConflict, relativePath, conflict)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check encrypted file conflict for %q: %w", relativePath, err)
		}
	}
	return nil
}

func rejectEncryptedMoveConflict(repoDir, sourcePath, destinationPath string) error {
	if !IsValidEncryptedFilePath(destinationPath) && !isPlainRuntimePath(destinationPath) {
		return nil
	}
	sibling := encryptedSiblingPath(destinationPath)
	if sibling == "" {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(repoDir, filepath.FromSlash(sibling))); err == nil {
		if sibling == sourcePath {
			return nil
		}
		return fmt.Errorf("%w: %q and %q", ErrEncryptedFileConflict, destinationPath, sibling)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check encrypted move conflict for %q: %w", destinationPath, err)
	}

	// A directory move can create a conflict below the destination even when
	// the destination entry itself does not exist.
	var paths []string
	if err := filepath.WalkDir(repoDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(repoDir, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if relative == ".git" {
			return filepath.SkipDir
		}
		if relative == sourcePath || strings.HasPrefix(relative, sourcePath+"/") {
			if entry.IsDir() {
				return nil
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		paths = append(paths, relative)
		return nil
	}); err != nil {
		return fmt.Errorf("scan encrypted move destination %q: %w", destinationPath, err)
	}
	if err := filepath.WalkDir(filepath.Join(repoDir, filepath.FromSlash(sourcePath)), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(repoDir, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if relative == sourcePath {
			paths = append(paths, destinationPath)
		} else {
			paths = append(paths, filepath.ToSlash(filepath.Join(destinationPath, strings.TrimPrefix(relative, sourcePath+"/"))))
		}
		return nil
	}); err != nil {
		return fmt.Errorf("scan encrypted move source %q: %w", sourcePath, err)
	}
	if err := ValidateEncryptedFilePaths(paths); err != nil {
		return err
	}
	return nil
}

func isPlainRuntimePath(path string) bool {
	return path != "" && !IsEncryptedFilePath(path) && filepath.Base(path) != ".enc"
}

func encryptedSiblingPath(path string) string {
	if IsEncryptedFilePath(path) {
		if !IsValidEncryptedFilePath(path) {
			return ""
		}
		return RuntimeFilePath(path)
	}
	return path + encryptedFileSuffix
}

func CapturePath(repoDir, relativePath string) (PathSnapshot, error) {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, relativePath)
	if err != nil {
		return PathSnapshot{}, err
	}
	if normalizedPath == "" {
		return PathSnapshot{}, ErrRepoPathInvalid
	}
	if normalizedPath == ".git" || strings.HasPrefix(normalizedPath, ".git/") {
		return PathSnapshot{}, ErrRepoPathProtected
	}
	if err := CheckNoSymlinks(repoDir, normalizedPath); err != nil {
		return PathSnapshot{}, err
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PathSnapshot{RelativePath: filepath.ToSlash(normalizedPath)}, nil
		}
		return PathSnapshot{}, fmt.Errorf("stat repo path %q: %w", normalizedPath, err)
	}
	tempDir, err := os.MkdirTemp("", "composia-repo-snapshot-*")
	if err != nil {
		return PathSnapshot{}, fmt.Errorf("create path snapshot for %q: %w", normalizedPath, err)
	}
	tempPath := filepath.Join(tempDir, "data")
	if info.IsDir() {
		if err := copyDirectory(absPath, tempPath); err != nil {
			_ = os.RemoveAll(tempDir)
			return PathSnapshot{}, err
		}
	} else {
		if err := copyFile(absPath, tempPath, info.Mode()); err != nil {
			_ = os.RemoveAll(tempDir)
			return PathSnapshot{}, err
		}
	}
	return PathSnapshot{
		RelativePath: filepath.ToSlash(normalizedPath),
		Exists:       true,
		TempDir:      tempDir,
	}, nil
}

func RestorePath(repoDir string, snapshot PathSnapshot) error {
	absPath, normalizedPath, err := resolveRepoPath(repoDir, snapshot.RelativePath)
	if err != nil {
		return err
	}
	if normalizedPath == "" {
		return ErrRepoPathInvalid
	}
	if normalizedPath == ".git" || strings.HasPrefix(normalizedPath, ".git/") {
		return ErrRepoPathProtected
	}
	if err := CheckNoSymlinks(repoDir, normalizedPath); err != nil {
		return err
	}
	if err := os.RemoveAll(absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear repo path %q during restore: %w", normalizedPath, err)
	}
	if !snapshot.Exists {
		return nil
	}
	tempPath := filepath.Join(snapshot.TempDir, "data")
	info, err := os.Lstat(tempPath)
	if err != nil {
		return fmt.Errorf("stat snapshot for %q: %w", normalizedPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o750); err != nil {
		return fmt.Errorf("create parent for restore of %q: %w", normalizedPath, err)
	}
	if info.IsDir() {
		return copyDirectory(tempPath, absPath)
	}
	return copyFile(tempPath, absPath, info.Mode())
}

func CleanupPathSnapshot(snapshot PathSnapshot) error {
	if snapshot.TempDir == "" {
		return nil
	}
	return os.RemoveAll(snapshot.TempDir)
}

func copyDirectory(sourcePath, destinationPath string) error {
	info, err := os.Lstat(sourcePath)
	if err != nil {
		return fmt.Errorf("stat source directory %q: %w", sourcePath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("copy source directory %q: %w", sourcePath, ErrRepoPathInvalid)
	}
	if !info.IsDir() {
		return fmt.Errorf("copy source directory %q: %w", sourcePath, ErrRepoPathNotDirectory)
	}
	if err := rejectDestinationSymlink(destinationPath); err != nil {
		return err
	}
	if err := rejectCopySourceSymlinks(sourcePath); err != nil {
		return err
	}
	if err := filecopy.Copy(sourcePath, destinationPath, filecopy.Options{
		OnSymlink: func(string) filecopy.SymlinkAction { return filecopy.Skip },
	}); err != nil {
		return fmt.Errorf("copy source directory %q to %q: %w", sourcePath, destinationPath, err)
	}
	return nil
}

func rejectCopySourceSymlinks(sourcePath string) error {
	return filepath.WalkDir(sourcePath, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("copy source path %q: %w", path, ErrRepoPathInvalid)
		}
		return nil
	})
}

func copyFile(sourcePath, destinationPath string, mode os.FileMode) error {
	info, err := os.Lstat(sourcePath)
	if err != nil {
		return fmt.Errorf("stat source file %q: %w", sourcePath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("copy source file %q: %w", sourcePath, ErrRepoPathInvalid)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("copy source file %q: %w", sourcePath, ErrRepoPathNotFile)
	}
	if err := rejectDestinationSymlink(destinationPath); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destinationPath), 0o750); err != nil {
		return fmt.Errorf("create destination parent for %q: %w", destinationPath, err)
	}
	source, err := os.Open(sourcePath) //nolint:gosec
	if err != nil {
		return fmt.Errorf("open source file %q: %w", sourcePath, err)
	}
	defer func() { _ = source.Close() }()
	destination, err := os.OpenFile(destinationPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode.Perm()) //nolint:gosec
	if err != nil {
		return fmt.Errorf("write destination file %q: %w", destinationPath, err)
	}
	defer func() { _ = destination.Close() }()
	if _, err := io.Copy(destination, source); err != nil {
		return fmt.Errorf("copy source file %q to %q: %w", sourcePath, destinationPath, err)
	}
	return nil
}

func rejectDestinationSymlink(path string) error {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("destination path %q: %w", path, ErrRepoPathInvalid)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat destination path %q: %w", path, err)
	}
	return nil
}

func CheckNoSymlinks(repoDir, normalizedPath string) error {
	absRepoDir, err := filepath.Abs(repoDir)
	if err != nil {
		return fmt.Errorf("resolve repo root %q: %w", repoDir, err)
	}
	info, err := os.Lstat(absRepoDir)
	if err != nil {
		return fmt.Errorf("stat repo root %q: %w", repoDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrRepoPathInvalid
	}
	if normalizedPath == "" {
		return nil
	}

	parts := strings.Split(filepath.Clean(normalizedPath), string(filepath.Separator))
	current := absRepoDir
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrRepoPathInvalid
		}
	}
	return nil
}

func resolveRepoPath(repoDir, relativePath string) (string, string, error) {
	var err error
	relativePath, err = NormalizePath(relativePath)
	if err != nil {
		return "", "", err
	}

	absRepoDir, err := filepath.Abs(repoDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo root %q: %w", repoDir, err)
	}
	absPath := absRepoDir
	if relativePath != "" {
		absPath, err = securejoin.SecureJoin(absRepoDir, relativePath)
		if err != nil {
			return "", "", fmt.Errorf("resolve repo path %q: %w", relativePath, err)
		}
	}
	cleanAbsPath := filepath.Clean(absPath)
	cleanRepoRoot := filepath.Clean(absRepoDir)
	if cleanAbsPath != cleanRepoRoot && !strings.HasPrefix(cleanAbsPath, cleanRepoRoot+string(filepath.Separator)) {
		return "", "", ErrRepoPathInvalid
	}
	return cleanAbsPath, relativePath, nil
}
