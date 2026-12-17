package repo

import (
	"context"
	"errors"
)

// Discovery always means saved declarations. The workspace editor reads drafts via LoadServiceMeta.
func DiscoverServices(repoDir string, nodes map[string]struct{}) ([]Service, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, "HEAD")
	if errors.Is(err, errUnbornHead) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return catalog.Services(nodes), nil
}

func FindService(repoDir string, nodes map[string]struct{}, name string) (Service, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, "HEAD")
	if err != nil {
		return Service{}, err
	}
	return catalog.Find(name, nodes)
}

func FindServiceAtRevision(repoDir, revision, dir string, nodes map[string]struct{}) (Service, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, revision)
	if err != nil {
		return Service{}, err
	}
	return catalog.ByDirectory(dir, nodes)
}

func FindHistoricalServiceAtRevision(repoDir, revision, dir string) (Service, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, revision)
	if err != nil {
		return Service{}, err
	}
	return catalog.Historical(dir)
}

func FindRusticInfraService(repoDir string, nodes map[string]struct{}) (Service, error) {
	return FindRusticInfraServiceAtRevision(repoDir, "HEAD", nodes)
}

func FindRusticInfraServiceAtRevision(repoDir, revision string, nodes map[string]struct{}) (Service, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, revision)
	if err != nil {
		return Service{}, err
	}
	return catalog.Rustic(nodes)
}

func FindCaddyInfraService(repoDir string, nodes map[string]struct{}) (Service, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, "HEAD")
	if err != nil {
		return Service{}, err
	}
	return catalog.Caddy(nodes)
}

func AffectedServicesFromChangedFiles(repoDir string, changedFiles []string) ([]string, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, "HEAD")
	if err != nil {
		return nil, err
	}
	return catalog.AffectedServices(changedFiles), nil
}

func ListServiceMetaFilesAtRevision(repoDir, revision string) ([]string, error) {
	catalog, err := CatalogAt(context.Background(), repoDir, revision)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(catalog.dirs))
	for _, dir := range catalog.dirs {
		paths = append(paths, dir+"/"+MetaFileName)
	}
	return paths, nil
}
