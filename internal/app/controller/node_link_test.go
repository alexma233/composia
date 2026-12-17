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
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func nodeLinkClients(t *testing.T, links *nodeLinks) func(string) agentv1connect.NodeLinkServiceClient {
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
	client := nodeLinkClients(t, links)
	main := client("main")
	connectNode := func() agentv1connect.NodeLinkServiceOpenLinkClientStream {
		t.Helper()
		stream, err := main.OpenLink(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		if err := stream.SendHeaders(); err != nil {
			t.Fatal(err)
		}
		if hello, err := stream.Receive(); err != nil || hello.GetRequestId() != "" {
			t.Fatalf("handshake: %v, %v", hello, err)
		}
		if err := stream.Send(&agentv1.OpenLinkRequest{NodeId: "main"}); err != nil {
			t.Fatal(err)
		}
		if err := stream.CloseSend(); err != nil {
			t.Fatal(err)
		}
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

func TestNodeLinkPollCorrelatesRepliesAndCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	links := &nodeLinks{}
	client := nodeLinkClients(t, links)
	main := client("main")
	poll := &agentv1.PollLinkRequest{NodeId: "main"}
	if _, err := client("other").PollLink(ctx, poll); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("wrong bearer: %v", err)
	}
	link := links.node("main")
	calls := make([]*nodeCall, 0, 2)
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
		call, err := link.start(request)
		if err != nil {
			t.Fatal(err)
		}
		offer, err := main.PollLink(ctx, poll)
		if err != nil || offer.GetRequestId() != call.id || offer.GetRequest().GetListVolumes().GetIncludeSizes() != sizes {
			t.Fatalf("poll: %v, %v", offer, err)
		}
		calls = append(calls, call)
	}
	result := &agentv1.NodeResult{Value: &agentv1.NodeResult_ListVolumes{ListVolumes: &controllerv1.ListNodeVolumesResponse{Volumes: []*controllerv1.VolumeInfo{{Name: "data", SizeKnown: true, UsageKnown: true}}}}}
	reply := &agentv1.ReplyLinkRequest{RequestId: calls[1].id, Result: result}
	if _, err := client("other").ReplyLink(ctx, reply); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("wrong node reply: %v", err)
	}
	if _, err := main.ReplyLink(ctx, reply); err != nil {
		t.Fatal(err)
	}
	if _, err := main.ReplyLink(ctx, reply); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("accepted duplicate: %v", err)
	}
	select {
	case message := <-calls[1].incoming:
		volume := message.GetListVolumes().GetVolumes()[0]
		if !volume.GetSizeKnown() || !volume.GetUsageKnown() || volume.GetSizeBytes() != 0 {
			t.Fatalf("metric availability lost: %v", volume)
		}
	default:
		t.Fatal("reply delivered to the wrong caller")
	}
	calls[1].close()
	poll.ActiveIds = []string{calls[0].id}
	calls[0].close()
	if offer, err := main.PollLink(ctx, poll); err != nil || len(offer.GetCanceledIds()) != 1 || offer.GetCanceledIds()[0] != calls[0].id {
		t.Fatalf("poll cancellation: %v, %v", offer, err)
	}
	reply.RequestId = calls[0].id
	if _, err := main.ReplyLink(ctx, reply); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("accepted late result: %v", err)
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
