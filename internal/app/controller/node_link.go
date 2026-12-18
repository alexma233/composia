package controller

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Sessions cannot consume all the slots for short-lived requests, or vice versa.
const nodeCallsPerKind = 16

type nodeLinkServer struct {
	*nodeLinks
	reports *agentReportServer
}

type nodeLinks struct {
	mu    sync.Mutex
	nodes map[string]*nodeLink
}

type nodeLink struct {
	mu      sync.Mutex
	stream  chan struct{}
	changed chan struct{}
	calls   map[string]*nodeCall
}

type nodeCall struct {
	link         *nodeLink
	id           string
	request      *agentv1.NodeRequest
	owner        chan struct{}
	offered      bool
	claimed      bool
	claimTimeout *time.Timer
	interrupt    func()
	incoming     chan *agentv1.NodeResult
	input        chan *agentv1.OpenSessionResponse
	done         chan struct{}
}

func (links *nodeLinks) node(nodeID string) *nodeLink {
	links.mu.Lock()
	defer links.mu.Unlock()
	if links.nodes == nil {
		links.nodes = make(map[string]*nodeLink)
	}
	if links.nodes[nodeID] == nil {
		links.nodes[nodeID] = &nodeLink{changed: make(chan struct{}), calls: make(map[string]*nodeCall)}
	}
	return links.nodes[nodeID]
}

func (link *nodeLink) notifyLocked() {
	close(link.changed)
	link.changed = make(chan struct{})
}

func (links *nodeLinks) revoke(nodeID string) {
	link := links.node(nodeID)
	link.mu.Lock()
	defer link.mu.Unlock()
	link.disconnectLocked(link.stream)
	for _, call := range link.calls {
		call.closeLocked()
	}
	link.notifyLocked()
}

func (link *nodeLink) connect(ctx context.Context) chan struct{} {
	link.mu.Lock()
	defer link.mu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	link.disconnectLocked(link.stream)
	link.stream = make(chan struct{})
	link.notifyLocked()
	return link.stream
}

func (link *nodeLink) disconnect(stream chan struct{}) {
	link.mu.Lock()
	defer link.mu.Unlock()
	link.disconnectLocked(stream)
}

func (link *nodeLink) disconnectLocked(stream chan struct{}) {
	if stream == nil || stream != link.stream {
		return
	}
	link.stream = nil
	close(stream)
	for _, call := range link.calls {
		if call.owner == stream {
			call.closeLocked()
		}
	}
	link.notifyLocked()
}

func (link *nodeLink) start(request *agentv1.NodeRequest) (*nodeCall, error) {
	link.mu.Lock()
	defer link.mu.Unlock()
	session := request.GetOpenExec() != nil || request.GetLogs() != nil
	if session && link.stream == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "node has no active streaming link")
	}
	count := 0
	for _, call := range link.calls {
		if (call.input != nil) == session {
			count++
		}
	}
	if count >= nodeCallsPerKind {
		return nil, connect.NewError(connect.CodeResourceExhausted, "too many live requests for this node")
	}
	call := &nodeCall{
		link: link, id: uuid.NewString(), request: request, owner: link.stream,
		incoming: make(chan *agentv1.NodeResult, 1), done: make(chan struct{}),
	}
	if session {
		call.input = make(chan *agentv1.OpenSessionResponse, 8)
		// A stalled control stream must not reserve an interactive slot indefinitely.
		call.claimTimeout = time.AfterFunc(10*time.Second, call.close)
	}
	link.calls[call.id] = call
	link.notifyLocked()
	return call, nil
}

func (call *nodeCall) close() {
	link := call.link
	link.mu.Lock()
	defer link.mu.Unlock()
	if link.calls[call.id] == call {
		call.closeLocked()
		link.notifyLocked()
	}
}

func (call *nodeCall) closeLocked() {
	if call.claimTimeout != nil {
		call.claimTimeout.Stop()
	}
	if call.interrupt != nil {
		call.interrupt()
	}
	delete(call.link.calls, call.id)
	close(call.done)
}

// A call leaves the waiting set exactly once. A lost response must never replay exec.
func (link *nodeLink) next(stream chan struct{}) (*nodeCall, <-chan struct{}) {
	link.mu.Lock()
	defer link.mu.Unlock()
	if link.stream == stream {
		for _, call := range link.calls {
			if !call.offered {
				call.offered = true
				call.owner = stream
				return call, nil
			}
		}
	}
	return nil, link.changed
}

func (link *nodeLink) claim(id string) (*nodeCall, error) {
	link.mu.Lock()
	defer link.mu.Unlock()
	call := link.calls[id]
	if call == nil || !call.offered || call.claimed || call.owner == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "request is not pending for this node")
	}
	if call.claimTimeout != nil && !call.claimTimeout.Stop() {
		return nil, connect.NewError(connect.CodeDeadlineExceeded, "request expired before session opened")
	}
	call.claimTimeout = nil
	call.claimed = true
	return call, nil
}

func (server *nodeLinkServer) OpenLink(ctx context.Context, stream agentv1connect.NodeLinkServiceOpenLinkServerStream) error {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	// A buffering proxy must not take ownership of calls before proving full duplex.
	if err := stream.Send(&agentv1.OpenLinkResponse{Frame: &agentv1.OpenLinkResponse_ExecutionProtocol{ExecutionProtocol: task.ExecutionProtocol}}); err != nil {
		return err
	}
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello.GetExecutionProtocol() != task.ExecutionProtocol {
		return connect.Errorf(connect.CodeFailedPrecondition, "upgrade the agent to support control protocol %d", task.ExecutionProtocol)
	}
	if hello.GetNodeId() != nodeID {
		return connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	link := server.node(nodeID)
	owner := link.connect(ctx)
	if owner == nil {
		return ctx.Err()
	}
	defer link.disconnect(owner)
	queue := server.reports.taskQueue.Subscribe()
	defer server.reports.taskQueue.Unsubscribe(queue)
	frames, done := rpcutil.Receive(ctx, stream.Receive)
	deadline := time.NewTimer(heartbeatOfflineAfter)
	defer deadline.Stop()
	ready := false
	for {
		call, changed := link.next(owner)
		if call != nil {
			if err := stream.Send(&agentv1.OpenLinkResponse{Frame: &agentv1.OpenLinkResponse_RequestId{RequestId: call.id}}); err != nil {
				return err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-owner:
			return nil
		case <-deadline.C:
			return connect.NewError(connect.CodeDeadlineExceeded, "node heartbeat timed out")
		case err := <-done:
			return err
		case <-changed:
			continue
		case <-queue:
		case req := <-frames:
			switch frame := req.Frame.(type) {
			case *agentv1.OpenLinkRequest_Heartbeat:
				if err := server.reports.recordHeartbeat(ctx, nodeID, frame.Heartbeat); err != nil {
					return err
				}
				deadline.Reset(heartbeatOfflineAfter)
				if err := stream.Send(&agentv1.OpenLinkResponse{Frame: &agentv1.OpenLinkResponse_HeartbeatAck{HeartbeatAck: timestamppb.Now()}}); err != nil {
					return err
				}
			case *agentv1.OpenLinkRequest_DockerStats:
				if err := server.reports.recordDockerStats(ctx, nodeID, frame.DockerStats); err != nil {
					return err
				}
				continue
			case *agentv1.OpenLinkRequest_ReadyForExecution:
				if !frame.ReadyForExecution || ready {
					return connect.NewError(connect.CodeFailedPrecondition, "expected a single readiness announcement")
				}
				ready = true
			default:
				return connect.NewError(connect.CodeInvalidArgument, "unexpected node control frame")
			}
		}
		// Heartbeats also recheck the durable queue if a wakeup was missed.
		if !ready || ctx.Err() != nil {
			continue
		}
		select {
		case <-owner:
			return nil
		default:
		}
		offer, err := server.claimExecution(ctx, nodeID)
		if errors.Is(err, store.ErrNoPendingTask) {
			continue
		}
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
		ready = false
		if err := stream.Send(&agentv1.OpenLinkResponse{Frame: &agentv1.OpenLinkResponse_Offer{Offer: offer}}); err != nil {
			return err
		}
	}
}

// A blocked HTTP/2 write cannot select on call.done. Disarm before the handler releases its writer.
func (call *nodeCall) send(ctx context.Context, send func(*agentv1.OpenSessionResponse) error, frame *agentv1.OpenSessionResponse) error {
	if transport, ok := ctx.Value(controllerCallKey{}).(*controllerCall); ok {
		call.link.mu.Lock()
		if call.link.calls[call.id] != call {
			call.link.mu.Unlock()
			return context.Canceled
		}
		call.interrupt = func() { _ = transport.response.SetWriteDeadline(time.Now()) }
		call.link.mu.Unlock()
		defer func() {
			call.link.mu.Lock()
			call.interrupt = nil
			call.link.mu.Unlock()
		}()
	}
	return send(frame)
}

func (links *nodeLinks) OpenSession(ctx context.Context, stream agentv1connect.NodeLinkServiceOpenSessionServerStream) error {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	call, err := links.node(nodeID).claim(first.GetRequestId())
	if err != nil {
		return err
	}
	if err := call.send(ctx, stream.Send, &agentv1.OpenSessionResponse{Frame: &agentv1.OpenSessionResponse_Request{Request: call.request}}); err != nil {
		call.close()
		return err
	}
	// Only this stream can block on its reader. Returning closes the request body.
	received := make(chan error, 1)
	go func() { received <- call.receive(ctx, stream) }()
	for {
		select {
		case <-call.done:
			return nil
		case <-ctx.Done():
			call.close()
			return ctx.Err()
		case err := <-received:
			if err != nil {
				call.close()
			}
			return err
		case input := <-call.input:
			if err := call.send(ctx, stream.Send, input); err != nil {
				call.close()
				return err
			}
		}
	}
}

func (call *nodeCall) receive(ctx context.Context, stream agentv1connect.NodeLinkServiceOpenSessionServerStream) error {
	for {
		frame, err := stream.Receive()
		if err != nil {
			return err
		}
		result := frame.GetResult()
		if result.GetValue() == nil {
			return connect.NewError(connect.CodeInvalidArgument, "result is required")
		}
		select {
		case <-call.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case call.incoming <- result:
		}
		if call.input == nil || result.GetError() != nil || result.GetClosed() {
			return nil
		}
	}
}
