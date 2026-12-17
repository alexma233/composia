package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func TestHelpAndCompletionMatchActionFlags(t *testing.T) {
	for _, tc := range []struct{ path, want, reject, defaultValue string }{
		{"service demo backup", "--data", "--image", "default 1s"},
		{"service demo update", "--set-image", "--yes", "default 1s"},
		{"service demo exec", "--no-tty", "--wait", "default 30s"},
		{"container main exec", "--stdin-file", "--follow", "default 30s"},
		{"container main remove", "--volumes", "--tty", "default 1s"},
		{"container main logs", "--timestamps", "--force", `default "100"`},
		{"image main remove", "--force", "--volumes", "default 1s"},
		{"network main list", "--search", "--force", "default 50"},
		{"task wait", "--interval", "--yes", "default 1s"},
		{"repo history", "--cursor", "--yes", "default 20"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			path := strings.Fields(tc.path)
			var help, direct, completion bytes.Buffer
			if err := PrintCommandUsage(&help, path); err != nil {
				t.Fatal(err)
			}
			if err := Run(t.Context(), append(path, "--help"), &direct, io.Discard); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(help.String(), "composia "+tc.path) || !strings.Contains(help.String(), tc.defaultValue) || help.String() != direct.String() {
				t.Fatalf("inconsistent help:\n%s\n--help:\n%s", help.String(), direct.String())
			}
			if err := Run(t.Context(), append(append([]string{"__completeNoDesc"}, path...), "--"), &completion, io.Discard); err != nil {
				t.Fatal(err)
			}
			for _, output := range []string{help.String(), completion.String()} {
				if !strings.Contains(output, tc.want) || strings.Contains(output, tc.reject) {
					t.Fatalf("want %s but not %s in:\n%s", tc.want, tc.reject, output)
				}
			}
			if err := Run(t.Context(), append(path, tc.reject), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "unknown flag: "+tc.reject) {
				t.Fatalf("%s: %v", tc.reject, err)
			}
		})
	}
}

func TestDynamicActionCompletion(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"service", "--token", "list", "demo", "tun"}, "tunnel-sync"},
		{[]string{"container", "list", "lo"}, "logs"},
		{[]string{"volume", "main", "r"}, "remove"},
		{[]string{"service", "demo", "backup", "--node", "one", "--no"}, "--node"},
	} {
		var out bytes.Buffer
		if err := Run(t.Context(), append([]string{"__completeNoDesc"}, tc.args...), &out, io.Discard); err != nil || !slices.Contains(strings.Fields(out.String()), tc.want) {
			t.Fatalf("completion for %v: %v: %s", tc.args, err, out.String())
		}
	}
}

type serviceQueries struct {
	controllerv1connect.UnimplementedServiceQueryServiceHandler
}

func (serviceQueries) ListServices(_ context.Context, req *controllerv1.ListServicesRequest) (*controllerv1.ListServicesResponse, error) {
	if req.Page != 1 || (req.PageSize != 200 && (req.PageSize != 50 || req.RuntimeStatus != "running")) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "unexpected list filters")
	}
	return &controllerv1.ListServicesResponse{Services: []*controllerv1.ServiceSummary{{Name: "demo"}}, TotalCount: 1}, nil
}

func (serviceQueries) GetService(_ context.Context, req *controllerv1.GetServiceRequest) (*controllerv1.GetServiceResponse, error) {
	if req.ServiceName != "demo" || !req.IncludeContainers {
		return nil, connect.NewError(connect.CodeInvalidArgument, "unexpected service target")
	}
	return &controllerv1.GetServiceResponse{Name: req.ServiceName, Instances: []*controllerv1.ServiceInstanceDetail{{NodeId: "main", Containers: []*controllerv1.ServiceContainerSummary{{ContainerId: "cid", Name: "app"}}}}}, nil
}

func TestGlobalFlagsReachControllerAndCompletion(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(envControllerHeaders, `{"X-Source":"env"}`)
	rpc := connect.NewServer()
	controllerv1connect.RegisterServiceQueryServiceHandler(rpc, serviceQueries{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	server := httptest.NewServer(http.StripPrefix(rpcutil.ControllerAPIBasePath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer list" || r.Header.Get("X-Source") != "cli" || r.Header.Get("X-Extra") != "one,two" {
			t.Error("missing or incorrect controller headers")
		}
		mux.ServeHTTP(w, r)
	})))
	defer server.Close()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-addr", server.URL, "-token=list", "-header", "X-Source: cli", "-header=X-Extra: one,two", "-json", "service", "list", "--status", "running"}, `"total_count"`},
		{[]string{"--addr", server.URL, "--header", "X-Source: cli", "service", "--token", "list", "list", "--status", "running", "--header=X-Extra: one,two", "--json=yes"}, `"total_count"`},
		{[]string{"--token=list", "service", "--addr", server.URL, "demo", "--header", "X-Source: cli", "ps", "--output=terse", "--header", "X-Extra: one,two"}, "main cid app"},
		{[]string{"service", "demo", "--containers", "--addr", server.URL, "--token", "list", "--header=X-Source: cli", "--header=X-Extra: one,two", "--output", "json"}, `"instances"`},
		{[]string{"__completeNoDesc", "--addr", server.URL, "service", "--header=X-Source: cli", "--token", "list", "--header", "X-Extra: one,two", "de"}, "demo"},
	} {
		var out bytes.Buffer
		if err := Run(t.Context(), tc.args, &out, io.Discard); err != nil || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v: %v: %s", tc.args, err, out.String())
		}
	}
}

func TestServiceActionAliasesAndRepeatedSelections(t *testing.T) {
	client := &serviceTestClient{}
	var out bytes.Buffer
	a := app{ctx: t.Context(), out: &out, client: &controllerClient{serviceCommands: client, repos: client}}
	if err := a.execute("service", "demo", "cloudflare-tunnel-sync", "--detach", "--json"); err != nil || client.action.GetAction() != controllerv1.ServiceAction_SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC || !json.Valid(out.Bytes()) {
		t.Fatalf("tunnel sync: %v, %v, %s", client.action, err, out.String())
	}
	if err := a.execute("service", "update", "update", "--node", "main, edge", "--node=other", "--image=api", "--use-detected", "--set-image", "app=1.2.3", "--no-backup", "--detach"); err != nil {
		t.Fatal(err)
	}
	if req := client.action; req.GetServiceName() != "update" || !slices.Equal(req.GetNodeIds(), []string{"main", "edge", "other"}) || len(req.GetImageUpdates()) != 2 || !req.GetImageUpdates()[0].GetUseDetected() || req.BackupBeforeUpdate == nil || req.GetBackupBeforeUpdate() || req.GetBaseRevision() != "base" {
		t.Fatalf("update: %v", req)
	}
}

type execClient struct {
	controllerv1connect.DockerCommandServiceClient
	request *controllerv1.RunContainerExecRequest
}

func (c *execClient) RunContainerExec(_ context.Context, req *controllerv1.RunContainerExecRequest) (*controllerv1.RunContainerExecResponse, error) {
	c.request = req
	return &controllerv1.RunContainerExecResponse{Stdout: "remote output"}, nil
}

func TestExecTTYAliasesRejectStdinFile(t *testing.T) {
	for _, flag := range []string{"-t", "--t", "--tty"} {
		a := app{ctx: t.Context(), out: io.Discard, errOut: io.Discard, client: &controllerClient{}}
		if err := a.execute("container", "main", "exec", flag, "--stdin-file", "data", "cid", "sh"); err == nil || !strings.Contains(err.Error(), "stdin-file cannot be used with --tty") {
			t.Fatalf("exec %s: %v", flag, err)
		}
	}
}

func TestExecPassesRemoteFlagsThrough(t *testing.T) {
	remote := []string{"sh", "-c", "echo ok", "--json", "--token", "remote", "--help", "-h", "--", "--timeout=1ms"}
	for _, prefix := range [][]string{
		{"service", "demo", "exec", "--no-tty", "--node=main", "--container", "app", "--"},
		{"service", "demo", "exec", "--no-tty"},
		{"container", "main", "exec", "--", "cid"},
		{"container", "main", "exec", "cid", "--"},
		{"container", "main", "exec", "cid"},
	} {
		client := &execClient{}
		var out bytes.Buffer
		a := app{ctx: t.Context(), out: &out, errOut: io.Discard, client: &controllerClient{services: serviceQueries{}, dockerCommands: client}}
		if err := a.execute(append(prefix, remote...)...); err != nil {
			t.Fatal(err)
		}
		if r := client.request; r.GetNodeId() != "main" || r.GetContainerId() != "cid" || !slices.Equal(r.GetCommand(), remote) || r.GetTimeoutSeconds() != 30 || r.GetMaxOutputBytes() != 1<<20 || a.cfg.token != "" || out.String() != "remote output" {
			t.Fatalf("%v: %v, %s", prefix, r, out.String())
		}
	}
}
