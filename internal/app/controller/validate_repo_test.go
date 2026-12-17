package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func TestRepoQueryServiceValidateRepoReturnsStructuredErrors(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml": "name: alpha\nnodes:\n  - main\nunknown_field: true\n",
		"beta/composia-meta.yaml":  "name: beta\nnodes:\n  - missing\n",
	})

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, &repoServer{catalog: newCatalogWorkspace(nil, &config.ControllerConfig{RepoDir: repoDir, Nodes: []config.NodeConfig{{ID: "main"}}})})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewRepoQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.ValidateRepo(context.Background(), &controllerv1.ValidateRepoRequest{})
	if err != nil {
		t.Fatalf("validate repo: %v", err)
	}
	if len(response.GetErrors()) != 2 {
		t.Fatalf("expected 2 validation errors, got %d: %+v", len(response.GetErrors()), response.GetErrors())
	}
	if response.GetErrors()[0].GetPath() == "" || response.GetErrors()[0].GetMessage() == "" {
		t.Fatalf("expected structured validation errors, got %+v", response.GetErrors()[0])
	}
}
