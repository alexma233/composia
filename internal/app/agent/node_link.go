package agent

import (
	"context"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

type nodeControl struct {
	ready   chan struct{}
	offers  chan *agentv1.ExecutionOffer
	reports chan *agentv1.OpenLinkRequest
	// Only the link loop owns this flag. A reconnect must not grant credit for a busy worker.
	idle bool
}

func (control *nodeControl) report(ctx context.Context, frame *agentv1.OpenLinkRequest) error {
	select {
	case control.reports <- frame:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (control *nodeControl) runNodeLink(ctx context.Context, client agentv1connect.NodeLinkServiceClient, cfg *config.AgentConfig) {
	for ctx.Err() == nil {
		err := control.serveNodeLink(ctx, client, cfg)
		if ctx.Err() != nil {
			return
		}
		log.Printf("node link disconnected: %v", err)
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

func (control *nodeControl) serveNodeLink(ctx context.Context, client agentv1connect.NodeLinkServiceClient, cfg *config.AgentConfig) error {
	ctx, cancel := context.WithCancelCause(ctx)
	var sessions sync.WaitGroup
	defer sessions.Wait()
	defer cancel(nil)
	watchdog := time.AfterFunc(heartbeatTimeout, func() {
		cancel(connect.NewError(connect.CodeDeadlineExceeded, "node link handshake or heartbeat acknowledgment timed out"))
	})
	defer watchdog.Stop()
	stream, err := client.OpenLink(ctx)
	if err != nil {
		return err
	}
	defer closeNodeStream(ctx, stream)()
	if err := stream.SendHeaders(); err != nil {
		return err
	}
	hello, err := stream.Receive()
	if err != nil {
		return err
	}
	if hello.GetExecutionProtocol() != task.ExecutionProtocol {
		return connect.Errorf(connect.CodeFailedPrecondition, "controller must support control protocol %d", task.ExecutionProtocol)
	}
	if err := stream.Send(&agentv1.OpenLinkRequest{Frame: &agentv1.OpenLinkRequest_Hello{
		Hello: &agentv1.LinkHello{NodeId: cfg.NodeID, ExecutionProtocol: task.ExecutionProtocol},
	}}); err != nil {
		return err
	}

	watchdog.Reset(heartbeatTimeout)
	startPeriodicTask(ctx, heartbeatInterval, "initial heartbeat", "heartbeat", func() error {
		return control.sendHeartbeat(ctx, cfg)
	})
	frames, done := rpcutil.Receive(ctx, stream.Receive)
	ready := &agentv1.OpenLinkRequest{Frame: &agentv1.OpenLinkRequest_ReadyForExecution{ReadyForExecution: true}}
	if control.idle {
		if err := stream.Send(ready); err != nil {
			return err
		}
	}

	// Leave room for completed streams to drain while the controller admits new calls.
	slots := make(chan struct{}, 64)
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case err := <-done:
			return err
		case <-control.ready:
			control.idle = true
			if err := stream.Send(ready); err != nil {
				return err
			}
		case report := <-control.reports:
			if err := stream.Send(report); err != nil {
				return err
			}
		case response := <-frames:
			switch {
			case response.GetHeartbeatAck() != nil:
				watchdog.Reset(heartbeatInterval + heartbeatTimeout)
			case response.GetOffer() != nil:
				if !control.idle {
					return connect.NewError(connect.CodeFailedPrecondition, "unexpected execution offer")
				}
				select {
				case control.offers <- response.GetOffer():
					control.idle = false
				case <-ctx.Done():
					return ctx.Err()
				}
			case response.GetRequestId() != "":
				select {
				case slots <- struct{}{}:
				case <-ctx.Done():
					return ctx.Err()
				}
				sessions.Go(func() {
					defer func() { <-slots }()
					if err := serveNodeSession(ctx, client, cfg.NodeID, response.GetRequestId()); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) && connect.CodeOf(err) != connect.CodeFailedPrecondition {
						log.Printf("node session failed: %v", err)
					}
				})
			default:
				return connect.NewError(connect.CodeInvalidArgument, "unexpected controller frame")
			}
		}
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
	case request.GetOpenExec() != nil:
		if request.GetOpenExec().GetNodeId() != nodeID {
			return nodeFailure(connect.NewError(connect.CodePermissionDenied, "request belongs to another node"))
		}
		err = server.streamExec(ctx, request.GetOpenExec(), input, send)
	case request.GetLogs() != nil:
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
