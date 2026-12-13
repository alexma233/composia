package repo

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

func FindServiceAtRevision(repoDir, revision, serviceDir string, availableNodeIDs map[string]struct{}) (Service, error) {
	return findServiceAtRevision(repoDir, revision, serviceDir, availableNodeIDs, false)
}

// Pinned configurations may name retired peers. Admission still validates the execution node.
func FindHistoricalServiceAtRevision(repoDir, revision, serviceDir string) (Service, error) {
	return findServiceAtRevision(repoDir, revision, serviceDir, nil, true)
}

func findServiceAtRevision(repoDir, revision, serviceDir string, availableNodeIDs map[string]struct{}, historical bool) (Service, error) {
	if strings.TrimSpace(revision) == "" {
		return Service{}, errors.New("service revision is required")
	}
	relativeMetaPath := filepath.ToSlash(filepath.Join(serviceDir, MetaFileName))
	content, err := ReadFileAtRevision(repoDir, revision, relativeMetaPath)
	if err != nil {
		return Service{}, err
	}

	var meta ServiceMeta
	decoder := yaml.NewDecoder(strings.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(&meta); err != nil {
		return Service{}, fmt.Errorf("decode service meta %q at revision %q: %w", relativeMetaPath, revision, err)
	}

	if historical {
		availableNodeIDs = make(map[string]struct{}, len(meta.Nodes))
		for _, node := range normalizedTargetNodes(meta) {
			availableNodeIDs[node] = struct{}{}
		}
	}
	service, err := strictServiceFromMeta(relativeMetaPath, meta, availableNodeIDs)
	if err != nil {
		return Service{}, err
	}
	service.Directory = filepath.Join(repoDir, filepath.FromSlash(serviceDir))
	service.MetaPath = filepath.Join(service.Directory, MetaFileName)
	return service, nil
}

func ListServiceMetaFilesAtRevision(repoDir, revision string) ([]string, error) {
	paths, err := ListFilesAtRevision(repoDir, revision, "")
	if err != nil {
		return nil, err
	}

	metaPaths := make([]string, 0)
	for _, path := range paths {
		path = filepath.ToSlash(path)
		if filepath.Base(path) != MetaFileName {
			continue
		}
		dir := filepath.Dir(path)
		if dir == "." || strings.Contains(dir, "/") {
			continue
		}
		metaPaths = append(metaPaths, path)
	}
	return metaPaths, nil
}

func FindRusticInfraServiceAtRevision(repoDir, revision string, availableNodeIDs map[string]struct{}) (Service, error) {
	if strings.TrimSpace(revision) == "" {
		return Service{}, errors.New("rustic infra service revision is required")
	}
	services, err := ListServiceMetaFilesAtRevision(repoDir, revision)
	if err != nil {
		return Service{}, err
	}

	var matched *Service
	for _, path := range services {
		content, err := ReadFileAtRevision(repoDir, revision, filepath.ToSlash(path))
		if err != nil {
			return Service{}, err
		}

		var meta ServiceMeta
		decoder := yaml.NewDecoder(strings.NewReader(content))
		decoder.KnownFields(true)
		if err := decoder.Decode(&meta); err != nil {
			return Service{}, fmt.Errorf("decode service meta %q at revision %q: %w", path, revision, err)
		}
		if meta.Infra == nil || meta.Infra.Rustic == nil {
			continue
		}

		service, err := strictServiceFromMeta(filepath.ToSlash(path), meta, availableNodeIDs)
		if err != nil {
			return Service{}, err
		}
		service.Directory = filepath.Join(repoDir, filepath.FromSlash(filepath.Dir(path)))
		service.MetaPath = filepath.Join(service.Directory, MetaFileName)
		if matched != nil {
			return Service{}, fmt.Errorf("rustic infra service is declared more than once: %s and %s", matched.MetaPath, service.MetaPath)
		}
		matched = &service
	}
	if matched != nil {
		return *matched, nil
	}
	return Service{}, errors.New("rustic infra service is not declared")
}
