package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
)

type waitOptions struct {
	wait     *bool
	follow   *bool
	timeout  *time.Duration
	interval *time.Duration
	showNode bool
}

func addWaitFlags(fs *flag.FlagSet) waitOptions {
	wait := fs.Bool("wait", false, "wait for the task to finish")
	follow := fs.Bool("follow", false, "stream task logs while waiting")
	timeout := fs.Duration("timeout", 0, "maximum wait duration")
	interval := fs.Duration("interval", time.Second, "poll interval")
	return waitOptions{wait: wait, follow: follow, timeout: timeout, interval: interval}
}

func (options waitOptions) shouldWait() bool {
	return (options.wait != nil && *options.wait) || (options.follow != nil && *options.follow)
}

func (application *app) printTaskActionWithWait(response *controllerv1.TaskActionResponse, options waitOptions) error {
	if err := application.printTaskAction(response); err != nil {
		return err
	}
	if !options.shouldWait() {
		return nil
	}
	return application.waitTask(response.GetTaskId(), options)
}

func (application *app) printServiceActionWithWait(response *controllerv1.RunServiceActionResponse, options waitOptions) error {
	if err := application.printServiceAction(response); err != nil {
		return err
	}
	if !options.shouldWait() {
		return nil
	}
	tasks := response.GetTasks()
	if len(tasks) == 0 {
		return errors.New("at least one task is required")
	}
	if len(tasks) > 1 {
		options.follow = nil
		options.showNode = true
		if options.timeout != nil && *options.timeout > 0 {
			batch := *application
			ctx, cancel := context.WithTimeout(application.ctx, *options.timeout)
			defer cancel()
			batch.ctx = ctx
			application = &batch
			options.timeout = nil
		}
	}
	var result error
	for _, queuedTask := range tasks {
		result = errors.Join(result, application.waitTask(queuedTask.GetTaskId(), options))
	}
	return result
}

func (application *app) waitTask(taskID string, options waitOptions) error {
	if taskID == "" {
		return errors.New("task_id is required")
	}
	ctx := application.ctx
	if options.timeout != nil && *options.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *options.timeout)
		defer cancel()
	}
	if options.follow != nil && *options.follow {
		if err := application.streamTaskLogs(ctx, taskID); err != nil {
			return err
		}
	}
	interval := time.Second
	if options.interval != nil && *options.interval > 0 {
		interval = *options.interval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		response, err := application.client.tasks.GetTask(ctx, &controllerv1.GetTaskRequest{TaskId: taskID})
		if err != nil {
			return err
		}
		status := response.GetStatus()
		if isTerminalStatus(status) {
			if !application.isJSONOutput() {
				fields := [][2]string{{"final_status", taskStatusText(status)}}
				if options.showNode && response.GetNodeId() != "" {
					fields = append(fields, [2]string{"node", response.GetNodeId()})
				}
				if err := application.writeKV(fields); err != nil {
					return err
				}
			}
			if status != controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED {
				return fmt.Errorf("task %s finished with status %s", taskID, taskStatusText(status))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (application *app) streamTaskLogs(ctx context.Context, taskID string) error {
	stream, err := application.client.tasks.TailTaskLogs(ctx, &controllerv1.TailTaskLogsRequest{TaskId: taskID})
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	for {
		msg, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			if err := application.printMessage(msg); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprint(application.out, msg.GetContent()); err != nil {
			return err
		}
	}
}

func isTerminalStatus(status controllerv1.TaskStatus) bool {
	switch status {
	case controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED, controllerv1.TaskStatus_TASK_STATUS_FAILED, controllerv1.TaskStatus_TASK_STATUS_CANCELLED:
		return true
	default:
		return false
	}
}
