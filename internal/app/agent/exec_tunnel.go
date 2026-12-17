package agent

import (
	"context"
	"errors"
	"fmt"
	"io"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/moby/moby/client"
)

func (server *dockerServer) streamExec(ctx context.Context, req *controllerv1.OpenContainerExecRequest, input <-chan *agentv1.OpenSessionResponse, send func(*agentv1.NodeResult) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	size := client.ConsoleSize{Height: uint(req.GetRows()), Width: uint(req.GetCols())}
	exec, err := server.client.cli.ExecCreate(ctx, req.GetContainerId(), client.ExecCreateOptions{
		TTY: true, AttachStdin: true, AttachStdout: true, AttachStderr: true,
		Cmd: req.GetCommand(), ConsoleSize: size,
	})
	if err != nil {
		return fmt.Errorf("create docker exec: %w", err)
	}
	attach, err := server.client.cli.ExecAttach(ctx, exec.ID, client.ExecAttachOptions{TTY: true, ConsoleSize: size})
	if err != nil {
		return fmt.Errorf("attach docker exec: %w", err)
	}
	defer attach.Close()
	if err := send(&agentv1.NodeResult{Value: &agentv1.NodeResult_Ready{Ready: true}}); err != nil {
		return err
	}
	// A blocked terminal read or write must not outlive the reverse stream.
	stopClose := context.AfterFunc(ctx, attach.Close)
	defer stopClose()
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		for {
			select {
			case <-ctx.Done():
				return
			case frame := <-input:
				var err error
				switch value := frame.GetFrame().(type) {
				case *agentv1.OpenSessionResponse_Stdin:
					_, err = attach.Conn.Write(value.Stdin)
				case *agentv1.OpenSessionResponse_Resize:
					_, err = server.client.cli.ExecResize(ctx, exec.ID, client.ExecResizeOptions{Height: uint(value.Resize.GetRows()), Width: uint(value.Resize.GetCols())})
				default:
					err = connect.NewError(connect.CodeInvalidArgument, "unexpected terminal input")
				}
				if err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	defer func() {
		cancel(nil)
		<-inputDone
	}()
	buffer := make([]byte, 4096)
	for {
		n, err := attach.Reader.Read(buffer)
		if n > 0 {
			if sendErr := send(&agentv1.NodeResult{Value: &agentv1.NodeResult_Output{Output: buffer[:n]}}); sendErr != nil {
				return sendErr
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
