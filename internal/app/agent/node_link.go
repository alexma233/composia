package agent

import (
	"context"
	"errors"
	"io"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
)

func runNodeLink(ctx context.Context, client agentv1connect.NodeLinkServiceClient, nodeID string) {
	for ctx.Err() == nil {
		connected, err := serveNodeLink(ctx, client, nodeID)
		if ctx.Err() != nil {
			return
		}
		if !connected {
			log.Printf("node link unavailable, falling back to polling: %v", err)
			err = pollNodeLink(ctx, client, nodeID)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("node link disconnected: %v", err)
		}
		if !sleepWithContext(ctx, time.Second) {
			return
		}
	}
}

// A half-open HTTP/2 request pipe can otherwise keep Receive blocked during reload.
func closeNodeStream(ctx context.Context, stream io.Closer) func() {
	closeStream := sync.OnceFunc(func() { _ = stream.Close() })
	stop := context.AfterFunc(ctx, closeStream)
	return func() {
		stop()
		closeStream()
	}
}

func serveNodeLink(ctx context.Context, client agentv1connect.NodeLinkServiceClient, nodeID string) (bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	var sessions sync.WaitGroup
	defer sessions.Wait()
	defer cancel()
	handshake := time.AfterFunc(heartbeatTimeout, cancel)
	defer handshake.Stop()
	stream, err := client.OpenLink(ctx)
	if err != nil {
		return false, err
	}
	err = stream.SendHeaders()
	defer closeNodeStream(ctx, stream)()
	if err != nil {
		return false, err
	}
	if _, err := stream.Receive(); err != nil {
		return false, err
	}
	if err := stream.Send(&agentv1.OpenLinkRequest{NodeId: nodeID}); err != nil {
		return false, err
	}
	if err := stream.CloseSend(); err != nil {
		return false, err
	}
	handshake.Stop()

	// Leave room for completed streams to drain while the controller admits new calls.
	slots := make(chan struct{}, 64)
	for {
		offer, err := stream.Receive()
		if err != nil {
			return true, err
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return true, ctx.Err()
		}
		sessions.Go(func() {
			defer func() { <-slots }()
			if err := serveNodeSession(ctx, client, nodeID, offer.GetRequestId()); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) && connect.CodeOf(err) != connect.CodeFailedPrecondition {
				log.Printf("node session failed: %v", err)
			}
		})
	}
}

func serveNodeSession(ctx context.Context, client agentv1connect.NodeLinkServiceClient, nodeID, id string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	handshake := time.AfterFunc(heartbeatTimeout, cancel)
	defer handshake.Stop()
	stream, err := client.OpenSession(ctx)
	if err != nil {
		return err
	}
	err = stream.SendHeaders()
	defer closeNodeStream(ctx, stream)()
	if err != nil {
		return err
	}
	if err := stream.Send(&agentv1.OpenSessionRequest{Frame: &agentv1.OpenSessionRequest_RequestId{RequestId: id}}); err != nil {
		return err
	}
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	handshake.Stop()
	input := make(chan *agentv1.OpenSessionResponse, 8)
	received := make(chan error, 1)
	go func() {
		// Receive even for unary calls so a disappearing caller cancels Docker immediately.
		defer cancel()
		for {
			frame, err := stream.Receive()
			if err != nil {
				received <- err
				return
			}
			select {
			case input <- frame:
			default:
				received <- connect.NewError(connect.CodeResourceExhausted, "exec session input queue is full")
				return
			}
		}
	}()
	send := func(result *agentv1.NodeResult) error {
		return stream.Send(&agentv1.OpenSessionRequest{Frame: &agentv1.OpenSessionRequest_Result{Result: result}})
	}
	result := runNodeRequest(ctx, nodeID, first.GetRequest(), input, send)
	if ctx.Err() == nil {
		if err := send(result); err != nil {
			return err
		}
		if err := stream.CloseSend(); err != nil {
			return err
		}
	}
	return <-received
}

func pollNodeLink(ctx context.Context, client agentv1connect.NodeLinkServiceClient, nodeID string) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	active := make(map[string]context.CancelFunc)
	for {
		poll, stop := context.WithTimeout(ctx, pullNextTaskTimeout)
		offer, err := client.PollLink(poll, &agentv1.PollLinkRequest{NodeId: nodeID, ActiveIds: slices.Collect(maps.Keys(active))})
		stop()
		if err != nil {
			return err
		}
		for _, id := range offer.GetCanceledIds() {
			if stop := active[id]; stop != nil {
				stop()
				delete(active, id)
			}
		}
		if offer.GetRequest() == nil {
			if len(active) == 0 && len(offer.GetCanceledIds()) == 0 {
				return nil // Re-probe streaming only when no work is in flight.
			}
			continue
		}
		id := offer.GetRequestId()
		if id == "" || active[id] != nil || len(active) >= 16 {
			return connect.NewError(connect.CodeFailedPrecondition, "invalid node link offer")
		}
		work, stop := context.WithCancel(ctx)
		active[id] = stop
		workers.Go(func() {
			defer stop()
			result := runNodeRequest(work, nodeID, offer.GetRequest(), nil, nil)
			if work.Err() != nil {
				return
			}
			report, end := context.WithTimeout(work, heartbeatTimeout)
			defer end()
			if _, err := client.ReplyLink(report, &agentv1.ReplyLinkRequest{RequestId: id, Result: result}); err != nil && work.Err() == nil {
				log.Printf("report node link result: %v", err)
			}
		})
	}
}

func runNodeRequest(ctx context.Context, nodeID string, request *agentv1.NodeRequest, input <-chan *agentv1.OpenSessionResponse, send func(*agentv1.NodeResult) error) *agentv1.NodeResult {
	if request.GetMethod() == nil {
		return nodeFailure(connect.NewError(connect.CodeInvalidArgument, "node request is required"))
	}
	if request.GetOpenExec() == nil && request.GetLogs() == nil {
		if err := request.GetDeadline().CheckValid(); err != nil {
			return nodeFailure(connect.NewError(connect.CodeInvalidArgument, "a valid node request deadline is required"))
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, request.GetDeadline().AsTime())
		defer cancel()
	}
	if ctx.Err() != nil {
		return nodeFailure(ctx.Err())
	}
	server, err := newDockerServer()
	if err != nil {
		return nodeFailure(err)
	}
	defer func() { _ = server.client.Close() }()
	var result *agentv1.NodeResult
	switch {
	case request.GetOpenExec() != nil && send != nil:
		if request.GetOpenExec().GetNodeId() != nodeID {
			return nodeFailure(connect.NewError(connect.CodePermissionDenied, "request belongs to another node"))
		}
		err = server.streamExec(ctx, request.GetOpenExec(), input, send)
	case request.GetLogs() != nil && send != nil:
		logs := request.GetLogs()
		if logs.GetNodeId() != nodeID {
			return nodeFailure(connect.NewError(connect.CodePermissionDenied, "request belongs to another node"))
		}
		err = server.streamContainerLogs(ctx, logs.GetContainerId(), logs.GetTail(), logs.GetTimestamps(), func(content string) error {
			return send(&agentv1.NodeResult{Value: &agentv1.NodeResult_Log{Log: &controllerv1.GetContainerLogsResponse{Content: content}}})
		})
	default:
		result, err = server.executeDockerQuery(ctx, nodeID, request)
	}
	if err != nil {
		return nodeFailure(err)
	}
	if result != nil {
		return result
	}
	return &agentv1.NodeResult{Value: &agentv1.NodeResult_Closed{Closed: true}}
}

func nodeFailure(err error) *agentv1.NodeResult {
	code := connect.CodeOf(err)
	switch {
	case errors.Is(err, context.Canceled):
		code = connect.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		code = connect.CodeDeadlineExceeded
	case code > connect.CodeUnavailable:
		code = connect.CodeInternal
	}
	if _, ok := agentv1.NodeError_Code_name[int32(code)]; !ok {
		code = connect.CodeInternal
	}
	return &agentv1.NodeResult{Value: &agentv1.NodeResult_Error{Error: &agentv1.NodeError{Code: agentv1.NodeError_Code(code), Message: err.Error()}}}
}
