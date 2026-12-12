package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
)

func TestCollectForgeImageCandidatesUsesGitHubAutoRepoURL(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/repos/example/api/releases" {
			t.Fatalf("unexpected path %q", request.URL.Path)
		}
		if request.URL.Query().Get("per_page") != "100" {
			t.Fatalf("unexpected query %q", request.URL.RawQuery)
		}
		if request.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("unexpected auth header %q", request.Header.Get("Authorization"))
		}
		_, _ = writer.Write([]byte(`[{"tag_name":"v1.2.3"},{"tag_name":"v1.3.0"}]`))
	}))
	defer server.Close()

	service := repo.Service{Meta: repo.ServiceMeta{Update: &repo.UpdateConfig{Images: map[string]repo.ImageUpdateConfig{
		"api": {
			Image:     "ghcr.io/example/api",
			Current:   repo.ImageUpdateCurrent{Env: &repo.ImageUpdateCurrentEnv{File: ".env", Key: "API_VERSION"}},
			Discovery: repo.ImageUpdateDiscovery{Sources: []repo.ImageUpdateDiscoverySource{{Type: "auto", RepoURL: "https://github.com/example/api"}}},
			Filter:    &repo.ImageUpdateFilter{Type: "semver"},
		},
	}}}}
	cfg := &config.ControllerConfig{Updates: &config.ControllerUpdatesConfig{ForgeAuth: &config.ControllerUpdatesForgeAuth{GitHub: config.ForgeAuthConfigs{{URL: "https://github.com", APIURL: server.URL, Token: "test-token"}}}}}

	options := serviceTaskCreateOptions{ImageNames: []string{"api"}}
	if err := collectForgeImageCandidates(t.Context(), cfg, service, &options); err != nil {
		t.Fatal(err)
	}
	candidates, sourceCandidates := options.ForgeCandidates, options.ForgeCandidateSources
	got := candidates["api"]
	if len(got) != 2 || got[0] != "v1.2.3" || got[1] != "v1.3.0" {
		t.Fatalf("unexpected candidates %+v", candidates)
	}
	if len(sourceCandidates) != 0 {
		t.Fatalf("unexpected source candidates %+v", sourceCandidates)
	}
}

func TestCollectForgeImageCandidatesSkipsAutoWithoutRepoHint(t *testing.T) {
	t.Parallel()

	service := repo.Service{Meta: repo.ServiceMeta{Update: &repo.UpdateConfig{Images: map[string]repo.ImageUpdateConfig{
		"api": {
			Image:     "ghcr.io/example/api",
			Current:   repo.ImageUpdateCurrent{Env: &repo.ImageUpdateCurrentEnv{File: ".env", Key: "API_VERSION"}},
			Discovery: repo.ImageUpdateDiscovery{Sources: []repo.ImageUpdateDiscoverySource{{Type: "auto"}}},
			Filter:    &repo.ImageUpdateFilter{Type: "semver"},
		},
	}}}}

	options := serviceTaskCreateOptions{ImageNames: []string{"api"}}
	if err := collectForgeImageCandidates(t.Context(), &config.ControllerConfig{}, service, &options); err != nil {
		t.Fatal(err)
	}
	candidates, sourceCandidates := options.ForgeCandidates, options.ForgeCandidateSources
	if len(candidates) != 0 || len(sourceCandidates) != 0 {
		t.Fatalf("expected no candidates, got %+v %+v", candidates, sourceCandidates)
	}
}

func TestForgeSourceFromRepoURLDetectsGitLab(t *testing.T) {
	t.Parallel()

	source, ok, err := forgeSourceFromRepoURL("https://gitlab.com/group/subgroup/project")
	if err != nil {
		t.Fatalf("forgeSourceFromRepoURL() error = %v", err)
	}
	if !ok || source.Type != "gitlab" || source.Project != "group/subgroup/project" {
		t.Fatalf("unexpected source %+v ok=%v", source, ok)
	}
}

func TestFetchForgeReleaseTagsSkipsPrereleasesAcrossPages(t *testing.T) {
	t.Parallel()

	var serverURL string
	pageCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		pageCalls++
		var body string
		link := ""
		switch {
		case strings.Contains(request.URL.RawQuery, "page=2") || strings.Contains(request.URL.RawQuery, "page=2&"):
			body = `[{"tag_name":"v1.2.3"},{"tag_name":"v1.2.2"}]`
		case strings.Contains(request.URL.RawQuery, "page=3"):
			body = `[{"tag_name":"v1.1.0"}]`
		default:
			body = `[{"tag_name":"v1.4.0-rc1","prerelease":true},{"tag_name":"v1.4.0-beta1","prerelease":true}]`
			link = `<` + serverURL + `/releases?per_page=100&page=2>; rel="next"`
		}
		if link != "" {
			writer.Header().Set("Link", link)
		}
		_, _ = writer.Write([]byte(body))
	}))
	serverURL = server.URL
	defer server.Close()

	source := repo.ImageUpdateDiscoverySource{Type: "github", Repo: "example/api", RepoURL: "https://github.com/example/api"}
	cfg := &config.ControllerConfig{Updates: &config.ControllerUpdatesConfig{ForgeAuth: &config.ControllerUpdatesForgeAuth{GitHub: config.ForgeAuthConfigs{{URL: "https://github.com", APIURL: server.URL}}}}}

	tags, err := fetchForgeReleaseTags(context.Background(), cfg, source, false)
	if err != nil {
		t.Fatalf("fetchForgeReleaseTags() error = %v", err)
	}
	if pageCalls != 2 {
		t.Fatalf("expected 2 page calls, got %d", pageCalls)
	}
	if len(tags) != 2 || tags[0] != "v1.2.3" || tags[1] != "v1.2.2" {
		t.Fatalf("unexpected tags %+v", tags)
	}
}

func TestFetchForgeReleaseTagsStripsConfiguredPrefix(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`[
			{"tag_name":"version/2026.5.6"},
			{"tag_name":"other/2026.8.0"},
			{"tag_name":"version/2026.8.0-rc1","prerelease":true}
		]`))
	}))
	defer server.Close()

	source := repo.ImageUpdateDiscoverySource{Type: "github", Repo: "goauthentik/authentik", TagPrefix: "version/"}
	cfg := &config.ControllerConfig{Updates: &config.ControllerUpdatesConfig{ForgeAuth: &config.ControllerUpdatesForgeAuth{GitHub: config.ForgeAuthConfigs{{APIURL: server.URL}}}}}

	tags, err := fetchForgeReleaseTags(context.Background(), cfg, source, false)
	if err != nil {
		t.Fatalf("fetchForgeReleaseTags() error = %v", err)
	}
	if len(tags) != 1 || tags[0] != "2026.5.6" {
		t.Fatalf("unexpected tags %+v", tags)
	}
}

func TestForgeSourceFromRepoURLDetectsCodebergAsForgejo(t *testing.T) {
	t.Parallel()

	source, ok, err := forgeSourceFromRepoURL("https://codeberg.org/owner/repo")
	if err != nil {
		t.Fatalf("forgeSourceFromRepoURL() error = %v", err)
	}
	if !ok || source.Type != "forgejo" || source.Repo != "owner/repo" || source.APIURL != "https://codeberg.org/api/v1" {
		t.Fatalf("unexpected source %+v ok=%v", source, ok)
	}
}

func TestForgeReleaseRequestInfersAPIURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		source  repo.ImageUpdateDiscoverySource
		auth    config.ControllerUpdatesForgeAuth
		wantURL string
	}{
		{"GitHub.com", repo.ImageUpdateDiscoverySource{Type: "github", Repo: "owner/repo"}, config.ControllerUpdatesForgeAuth{GitHub: config.ForgeAuthConfigs{{URL: "https://github.com/"}}}, "https://api.github.com/repos/owner/repo/releases?per_page=100"},
		{"GitHub Enterprise", repo.ImageUpdateDiscoverySource{Type: "github", Repo: "owner/repo"}, config.ControllerUpdatesForgeAuth{GitHub: config.ForgeAuthConfigs{{URL: "https://github.example.com/"}}}, "https://github.example.com/api/v3/repos/owner/repo/releases?per_page=100"},
		{"self-hosted GitLab", repo.ImageUpdateDiscoverySource{Type: "gitlab", Project: "group/project"}, config.ControllerUpdatesForgeAuth{GitLab: config.ForgeAuthConfigs{{URL: "https://gitlab.example.com/"}}}, "https://gitlab.example.com/api/v4/projects/group%2Fproject/releases?per_page=100"},
		{"self-hosted Forgejo", repo.ImageUpdateDiscoverySource{Type: "forgejo", Repo: "owner/repo"}, config.ControllerUpdatesForgeAuth{Forgejo: config.ForgeAuthConfigs{{URL: "https://forgejo.example.com/"}}}, "https://forgejo.example.com/api/v1/repos/owner/repo/releases?limit=100"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := &config.ControllerConfig{Updates: &config.ControllerUpdatesConfig{ForgeAuth: &test.auth}}
			endpoint, _, err := forgeReleaseRequest(test.source, cfg)
			if err != nil {
				t.Fatalf("forgeReleaseRequest() error = %v", err)
			}
			if endpoint != test.wantURL {
				t.Fatalf("unexpected endpoint %q", endpoint)
			}
		})
	}
}
