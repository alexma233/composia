package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func openTestLink(t *testing.T, ctx context.Context, client agentv1connect.NodeLinkServiceClient, nodeID string, protocol uint32) agentv1connect.NodeLinkServiceOpenLinkClientStream {
	t.Helper()
	stream, err := client.OpenLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SendHeaders(); err != nil {
		t.Fatal(err)
	}
	if hello, err := stream.Receive(); err != nil || hello.GetExecutionProtocol() != task.ExecutionProtocol {
		t.Fatalf("handshake: %v, %v", hello, err)
	}
	if err := stream.Send(&agentv1.OpenLinkRequest{Frame: &agentv1.OpenLinkRequest_Hello{Hello: &agentv1.LinkHello{NodeId: nodeID, ExecutionProtocol: protocol}}}); err != nil {
		t.Fatal(err)
	}
	return stream
}

func testExecutionOffer(t *testing.T, ctx context.Context, client *connect.Client, nodeID string) *agentv1.ExecutionOffer {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	link := openTestLink(t, ctx, agentv1connect.NewNodeLinkServiceClient(client), nodeID, task.ExecutionProtocol)
	defer func() { _ = link.Close() }()
	if err := link.Send(&agentv1.OpenLinkRequest{Frame: &agentv1.OpenLinkRequest_ReadyForExecution{ReadyForExecution: true}}); err != nil {
		t.Fatal(err)
	}
	response, err := link.Receive()
	if err != nil || response.GetOffer() == nil {
		t.Fatalf("execution offer: %v %v", response, err)
	}
	return response.GetOffer()
}

func nodeLinkClients(t *testing.T, links *nodeLinkServer) func(string) agentv1connect.NodeLinkServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	server := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) { return token, nil }))
	agentv1connect.RegisterNodeLinkServiceHandler(server, links)
	connecthttp.Mount(mux, server)
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	t.Cleanup(httpServer.Close)
	return func(node string) agentv1connect.NodeLinkServiceClient {
		client := connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL), rpcutil.NewStaticBearerAuthInterceptor(node))
		return agentv1connect.NewNodeLinkServiceClient(client)
	}
}

func TestNodeLinkSessionOwnershipAndReconnect(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	links := &nodeLinks{}
	client := nodeLinkClients(t, &nodeLinkServer{nodeLinks: links, reports: &agentReportServer{}})
	main := client("main")
	connectNode := func() agentv1connect.NodeLinkServiceOpenLinkClientStream {
		t.Helper()
		stream := openTestLink(t, ctx, main, "main", task.ExecutionProtocol)
		t.Cleanup(func() { _ = stream.Close() })
		return stream
	}
	claim := func(node, id string) (agentv1connect.NodeLinkServiceOpenSessionClientStream, *agentv1.NodeRequest, error) {
		t.Helper()
		stream, err := client(node).OpenSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		if err := stream.Send(&agentv1.OpenSessionRequest{Frame: &agentv1.OpenSessionRequest_RequestId{RequestId: id}}); err != nil {
			t.Fatal(err)
		}
		first, err := stream.Receive()
		return stream, first.GetRequest(), err
	}
	link := links.node("main")
	control := connectNode()
	call, err := link.start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_RunExec{RunExec: &controllerv1.RunContainerExecRequest{NodeId: "main", ContainerId: "ctr"}}})
	if err != nil {
		t.Fatal(err)
	}
	offer, err := control.Receive()
	if err != nil || offer.GetRequestId() != call.id {
		t.Fatalf("offer: %v %v", offer, err)
	}
	if _, _, err := claim("other", call.id); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("foreign claim: %v", err)
	}
	stream, request, err := claim("main", call.id)
	if err != nil || request.GetRunExec().GetContainerId() != "ctr" {
		t.Fatalf("claim: %v %v", request, err)
	}
	if _, _, err := claim("main", call.id); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("duplicate claim: %v", err)
	}
	newControl := connectNode()
	select {
	case <-call.done:
	case <-ctx.Done():
		t.Fatal("replacement did not cancel old request")
	}
	if _, err := stream.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("old session not closed: %v", err)
	}
	if _, err := control.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("old control not closed: %v", err)
	}
	if _, _, err := claim("main", call.id); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("stale claim: %v", err)
	}
	logs, err := link.start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_Logs{Logs: &controllerv1.GetContainerLogsRequest{NodeId: "main"}}})
	if err != nil {
		t.Fatal(err)
	}
	if next, err := newControl.Receive(); err != nil || next.GetRequestId() != logs.id {
		t.Fatalf("exec replayed or replacement dropped the request: %v %v", next, err)
	}
	logStream, _, err := claim("main", logs.id)
	if err != nil {
		t.Fatal(err)
	}
	logs.close()
	if _, err := logStream.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("canceled log stream not closed: %v", err)
	}
}

func TestNodeLinkRejectsWrongNodeAndProtocol(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := nodeLinkClients(t, &nodeLinkServer{nodeLinks: &nodeLinks{}, reports: &agentReportServer{}})("main")
	for _, tc := range []struct {
		node    string
		version uint32
		code    connect.Code
	}{
		{"other", task.ExecutionProtocol, connect.CodeUnauthenticated},
		{"main", task.ExecutionProtocol - 1, connect.CodeFailedPrecondition},
	} {
		link := openTestLink(t, ctx, client, tc.node, tc.version)
		if _, err := link.Receive(); connect.CodeOf(err) != tc.code {
			t.Fatalf("invalid hello: %v", err)
		}
		_ = link.Close()
	}
}

func TestVolumeQueryTimeout(t *testing.T) {
	t.Parallel()
	for _, sizes := range []bool{false, true} {
		request := &agentv1.NodeRequest{Method: &agentv1.NodeRequest_ListVolumes{ListVolumes: &controllerv1.ListNodeVolumesRequest{NodeId: "main", IncludeSizes: sizes}}}
		wait := 30 * time.Second
		if sizes {
			wait = 305 * time.Second
		}
		timeout, grace := dockerQueryTimeout(request)
		if timeout+grace != wait || (sizes && timeout != 300*time.Second) {
			t.Fatalf("volume timeout = %v plus %v grace", timeout, grace)
		}
	}
}

func TestNodeLinkBoundedAndIsolated(t *testing.T) {
	t.Parallel()
	links := &nodeLinks{}
	link := links.node("main")
	logs := &agentv1.NodeRequest{Method: &agentv1.NodeRequest_Logs{Logs: &controllerv1.GetContainerLogsRequest{NodeId: "main"}}}
	if _, err := link.start(logs); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("logs accepted without streaming: %v", err)
	}
	old := link.connect(t.Context())
	for range nodeCallsPerKind {
		if _, err := link.start(logs); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := link.start(logs); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("unbounded admission: %v", err)
	}
	query := &agentv1.NodeRequest{Method: &agentv1.NodeRequest_ListImages{ListImages: &controllerv1.ListNodeImagesRequest{NodeId: "main"}}}
	call, err := link.start(query)
	if err != nil {
		t.Fatalf("logs blocked live reads: %v", err)
	}
	go call.close()
	link.connect(t.Context())
	<-call.done
	current, err := link.start(logs)
	if err != nil {
		t.Fatal(err)
	}
	link.disconnect(old)
	select {
	case <-current.done:
		t.Fatal("old link cleanup canceled new session")
	default:
	}
	current.close()
}

type blockedSessionWriter struct {
	http.ResponseWriter
	deadline chan struct{}
}

func (w blockedSessionWriter) SetWriteDeadline(time.Time) error {
	close(w.deadline)
	return nil
}

func TestClosingNodeCallInterruptsPendingSend(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	writer := blockedSessionWriter{httptest.NewRecorder(), make(chan struct{})}
	ctx = context.WithValue(ctx, controllerCallKey{}, &controllerCall{response: http.NewResponseController(writer)})
	link := (&nodeLinks{}).node("main")
	link.connect(ctx)
	call, err := link.start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_OpenExec{OpenExec: &controllerv1.OpenContainerExecRequest{NodeId: "main"}}})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- call.send(ctx, func(*agentv1.OpenSessionResponse) error {
			close(started)
			select {
			case <-writer.deadline:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, &agentv1.OpenSessionResponse{})
	}()
	<-started
	call.close()
	if err := <-done; err != nil {
		t.Fatalf("blocked send outlived terminal: %v", err)
	}
}
