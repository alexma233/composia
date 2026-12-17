package controller

import (
	"context"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"github.com/google/uuid"
)

// Sessions cannot consume all the slots for short-lived requests, or vice versa.
const nodeCallsPerKind = 16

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
func (link *nodeLink) next(ctx context.Context, stream chan struct{}, active []string) (*nodeCall, []string, error) {
	for ctx.Err() == nil {
		link.mu.Lock()
		if stream != nil && stream != link.stream {
			link.mu.Unlock()
			return nil, nil, nil
		}
		var canceled []string
		for _, id := range active {
			if link.calls[id] == nil {
				canceled = append(canceled, id)
			}
		}
		if len(canceled) != 0 {
			link.mu.Unlock()
			return nil, canceled, nil
		}
		if stream == link.stream {
			for _, call := range link.calls {
				if !call.offered {
					call.offered = true
					call.owner = stream
					link.mu.Unlock()
					return call, nil, nil
				}
			}
		}
		changed := link.changed
		link.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
	return nil, nil, ctx.Err()
}

func (link *nodeLink) claim(id string, streaming bool) (*nodeCall, error) {
	link.mu.Lock()
	defer link.mu.Unlock()
	call := link.calls[id]
	if call == nil || !call.offered || call.claimed || (call.owner != nil) != streaming {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "request is not pending for this node")
	}
	if call.claimTimeout != nil && !call.claimTimeout.Stop() {
		return nil, connect.NewError(connect.CodeDeadlineExceeded, "request expired before session opened")
	}
	call.claimTimeout = nil
	call.claimed = true
	return call, nil
}

func (links *nodeLinks) OpenLink(ctx context.Context, stream agentv1connect.NodeLinkServiceOpenLinkServerStream) error {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	// A buffering proxy must not take ownership of calls before proving full duplex.
	if err := stream.Send(&agentv1.OpenLinkResponse{}); err != nil {
		return err
	}
	hello, err := stream.Receive()
	if err != nil {
		return err
	}
	if hello.GetNodeId() != nodeID {
		return connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	link := links.node(nodeID)
	owner := link.connect(ctx)
	if owner == nil {
		return ctx.Err()
	}
	defer link.disconnect(owner)
	for {
		call, _, err := link.next(ctx, owner, nil)
		if err != nil || call == nil {
			return err
		}
		if err := stream.Send(&agentv1.OpenLinkResponse{RequestId: call.id}); err != nil {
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
	call, err := links.node(nodeID).claim(first.GetRequestId(), true)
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

func (links *nodeLinks) PollLink(ctx context.Context, req *agentv1.PollLinkRequest) (*agentv1.PollLinkResponse, error) {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" || nodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	if len(req.GetActiveIds()) > nodeCallsPerKind {
		return nil, connect.NewError(connect.CodeInvalidArgument, "too many active requests")
	}
	pollCtx, cancel := context.WithTimeout(ctx, pullNextTaskMaxWait)
	defer cancel()
	call, canceled, err := links.node(nodeID).next(pollCtx, nil, req.GetActiveIds())
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	response := &agentv1.PollLinkResponse{CanceledIds: canceled}
	if call != nil {
		response.RequestId = call.id
		response.Request = call.request
	}
	return response, nil
}

func (links *nodeLinks) ReplyLink(ctx context.Context, req *agentv1.ReplyLinkRequest) (*agentv1.ReplyLinkResponse, error) {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	if req.GetResult().GetValue() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "result is required")
	}
	call, err := links.node(nodeID).claim(req.GetRequestId(), false)
	if err != nil {
		return nil, err
	}
	call.incoming <- req.GetResult()
	return &agentv1.ReplyLinkResponse{}, nil
}
