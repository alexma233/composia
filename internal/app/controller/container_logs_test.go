package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestDockerCommandServiceGetContainerLogsStreamsThroughAgentTunnel(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 18, 9, 59, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	links := &nodeLinks{}
	link := links.node("main")
	owner := link.connect(t.Context())
	defer link.disconnect(owner)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "web-admin", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterDockerCommandServiceHandler(rpcServer, &dockerCommandServer{
		db:    db,
		cfg:   &config.ControllerConfig{Nodes: []config.NodeConfig{{ID: "main"}}},
		links: links,
	})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewDockerCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	agentErrCh := make(chan error, 1)
	go func() {
		call, changed := link.next(owner)
		for call == nil {
			select {
			case <-ctx.Done():
				agentErrCh <- ctx.Err()
				return
			case <-changed:
				call, changed = link.next(owner)
			}
		}
		req := call.request.GetLogs()
		if req.GetContainerId() != "ctr" || req.GetTail() != "2" || req.GetTimestamps() {
			agentErrCh <- fmt.Errorf("unexpected log request %v", req)
			return
		}
		for _, result := range []*agentv1.NodeResult{
			{Value: &agentv1.NodeResult_Log{Log: &controllerv1.GetContainerLogsResponse{Content: "hello\n"}}},
			{Value: &agentv1.NodeResult_Log{Log: &controllerv1.GetContainerLogsResponse{Content: "world\n"}}},
			{Value: &agentv1.NodeResult_Closed{Closed: true}},
		} {
			select {
			case call.incoming <- result:
			case <-ctx.Done():
				agentErrCh <- ctx.Err()
				return
			}
		}
		agentErrCh <- nil
	}()

	stream, err := client.GetContainerLogs(ctx, &controllerv1.GetContainerLogsRequest{NodeId: "main", ContainerId: "ctr", Tail: "2"})
	if err != nil {
		t.Fatalf("get container logs: %v", err)
	}
	defer func() { _ = stream.Close() }()

	msg, err := stream.Receive()
	if err != nil {
		t.Fatalf("expected first log chunk, got err=%v", err)
	}
	if msg.GetContent() != "hello\n" {
		t.Fatalf("unexpected first log chunk %q", msg.GetContent())
	}

	msg, err = stream.Receive()
	if err != nil {
		t.Fatalf("expected second log chunk, got err=%v", err)
	}
	if msg.GetContent() != "world\n" {
		t.Fatalf("unexpected second log chunk %q", msg.GetContent())
	}

	if _, err := stream.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected container log stream to close cleanly, got %v", err)
	}

	if err := <-agentErrCh; err != nil {
		t.Fatal(err)
	}
}
