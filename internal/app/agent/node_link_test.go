package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type heartbeatPeer struct {
	agentv1connect.UnimplementedNodeLinkServiceHandler
}

func (heartbeatPeer) OpenLink(ctx context.Context, stream agentv1connect.NodeLinkServiceOpenLinkServerStream) error {
	if err := stream.Send(&agentv1.OpenLinkResponse{Frame: &agentv1.OpenLinkResponse_ExecutionProtocol{ExecutionProtocol: task.ExecutionProtocol}}); err != nil {
		return err
	}
	if _, err := stream.Receive(); err != nil {
		return err
	}
	for i := range 11 {
		frame, err := stream.Receive()
		if err != nil || frame.GetHeartbeat() == nil {
			return connect.NewError(connect.CodeInvalidArgument, "expected heartbeat")
		}
		// Simulate a half-open link after ten successful heartbeats.
		if i == 10 {
			<-ctx.Done()
			return ctx.Err()
		}
		if err := stream.Send(&agentv1.OpenLinkResponse{Frame: &agentv1.OpenLinkResponse_HeartbeatAck{HeartbeatAck: timestamppb.Now()}}); err != nil {
			return err
		}
	}
	return nil
}

func TestNodeLinkIdleHeartbeatAndMissingAck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	synctest.Test(t, func(t *testing.T) {
		server := connect.NewServer()
		agentv1connect.RegisterNodeLinkServiceHandler(server, heartbeatPeer{})
		client := agentv1connect.NewNodeLinkServiceClient(connect.NewClient(connectinprocess.New(server)))
		control := &nodeControl{reports: make(chan *agentv1.OpenLinkRequest)}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
		defer cancel()
		start := time.Now()
		err := control.serveNodeLink(ctx, client, &config.AgentConfig{NodeID: "main", StateDir: dir})
		if elapsed := time.Since(start); err == nil || elapsed != 10*heartbeatInterval+heartbeatTimeout {
			t.Fatalf("control stream ended after %s: %v", elapsed, err)
		}
	})
}
