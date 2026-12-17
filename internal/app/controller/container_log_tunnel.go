package controller

import (
	"context"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
)

func (server *dockerCommandServer) GetContainerLogs(ctx context.Context, req *controllerv1.GetContainerLogsRequest, stream controllerv1connect.DockerCommandServiceGetContainerLogsServerStream) error {
	if req.GetNodeId() == "" || req.GetContainerId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}
	if err := validateNodeForDockerQuery(ctx, server.db, server.cfg, req.GetNodeId()); err != nil {
		return err
	}
	if server.links == nil {
		return connect.NewError(connect.CodeFailedPrecondition, "node link is not configured")
	}
	call, err := server.links.node(req.GetNodeId()).start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_Logs{Logs: req}})
	if err != nil {
		return err
	}
	defer call.close()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-call.done:
			return connect.NewError(connect.CodeUnavailable, "node link disconnected")
		case result := <-call.incoming:
			switch {
			case result.GetClosed():
				return nil
			case result.GetError() != nil:
				return nodeResultError(result.GetError())
			case result.GetLog() != nil:
				if result.GetLog().GetContent() != "" {
					if err := stream.Send(result.GetLog()); err != nil {
						return err
					}
				}
			default:
				return connect.NewError(connect.CodeInternal, "unexpected container log response")
			}
		}
	}
}
