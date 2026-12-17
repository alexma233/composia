package controller

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
)

func (server *agentReportServer) UploadTaskLogs(ctx context.Context, stream agentv1connect.AgentReportServiceUploadTaskLogsServerStream) error {
	var attempt, execution string
	for {
		message, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if message.GetSeq() == 0 {
			return connect.NewError(connect.CodeInvalidArgument, "seq must be greater than 0")
		}
		if attempt == "" {
			attempt, execution = message.GetAttemptId(), message.GetExecutionId()
			if _, err := validateTaskExecutionRequest(ctx, attempt, execution); err != nil {
				return err
			}
			if err := ensureTaskNodeMatch(ctx, server.db, attempt); err != nil {
				return err
			}
		} else if attempt != message.GetAttemptId() || execution != message.GetExecutionId() {
			return connect.NewError(connect.CodeInvalidArgument, "all log events in one stream must use the same attempt_id and execution_id")
		}
		seq, err := server.db.AppendTaskLog(ctx, attempt, execution, message.GetSeq(), func(path string) error {
			return appendTaskLogRaw(path, message.GetContent())
		})
		if err != nil {
			return executionError(err)
		}
		if err := stream.Send(&agentv1.UploadTaskLogsResponse{AttemptId: attempt, LastConfirmedSeq: seq}); err != nil {
			return err
		}
	}
}
