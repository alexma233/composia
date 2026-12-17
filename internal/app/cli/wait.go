package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

type waitOptions struct {
	wait     *bool
	follow   *bool
	timeout  *time.Duration
	interval *time.Duration
}

func addWaitFlags(cmd *cobra.Command) waitOptions {
	fs := cmd.Flags()
	wait := fs.Bool("wait", false, "wait for the task to finish")
	follow := fs.Bool("follow", false, "stream task logs while waiting")
	timeout := fs.Duration("timeout", 0, "maximum wait duration")
	interval := fs.Duration("interval", time.Second, "poll interval")
	return waitOptions{wait: wait, follow: follow, timeout: timeout, interval: interval}
}

func (options waitOptions) shouldWait() bool {
	return (options.wait != nil && *options.wait) || (options.follow != nil && *options.follow)
}

func (application *app) printTaskActionWithWait(response *controllerv1.OperationActionResponse, options waitOptions) error {
	if err := application.printTaskAction(response); err != nil {
		return err
	}
	if !options.shouldWait() {
		return nil
	}
	return application.waitTask(cmp.Or(response.GetOperationId(), response.GetAttemptId()), options)
}

func (application *app) printServiceActionWithWait(response *controllerv1.RunServiceActionResponse, options waitOptions) error {
	if err := application.printServiceAction(response); err != nil {
		return err
	}
	if !options.shouldWait() {
		return nil
	}
	tasks := response.GetAttempts()
	if len(tasks) == 0 {
		return errors.New("at least one task is required")
	}
	return application.waitTask(tasks[0].GetOperationId(), options)
}

func (application *app) waitTask(taskID string, options waitOptions) error {
	if taskID == "" {
		return errors.New("operation ID is required")
	}
	ctx := application.ctx
	if options.timeout != nil && *options.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *options.timeout)
		defer cancel()
	}
	// A log stream stays open during manual validation, so poll independently of it.
	var logs <-chan error
	var stopLogs context.CancelFunc
	var activity chan struct{}
	if options.follow != nil && *options.follow {
		streamCtx, cancel := context.WithCancel(ctx)
		stopLogs = cancel
		activity = make(chan struct{}, 1)
		done := make(chan error, 1)
		var stream sync.WaitGroup
		stream.Go(func() { done <- application.streamTaskLogs(streamCtx, taskID, activity) })
		defer stream.Wait()
		defer cancel()
		logs = done
	}
	interval := time.Second
	if options.interval != nil && *options.interval > 0 {
		interval = *options.interval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		response, err := application.client.tasks.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: taskID})
		if err != nil {
			return err
		}
		status := response.GetStatus()
		if status == controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION {
			return fmt.Errorf("task %s is awaiting_confirmation: validate with task get and logs before resolving", taskID)
		}
		if isTerminalStatus(status) {
			if logs != nil {
				if err := drainTaskLogs(logs, activity, stopLogs); err != nil {
					return err
				}
			}
			if !application.isJSONOutput() {
				fields := [][2]string{{"final_status", taskStatusText(status)}}
				if response.GetTotalCount() > 0 {
					fields = append(fields, [2]string{"total", uintText(response.GetTotalCount())}, [2]string{"succeeded", uintText(response.GetSucceededCount())}, [2]string{"failed", uintText(response.GetFailedCount())})
				}
				for _, attempt := range response.Attempts {
					if attempt.Latest && attempt.NodeId != "" {
						fields = append(fields, [2]string{attempt.NodeId, taskStatusText(attempt.Status)})
					}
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
		case err := <-logs:
			logs = nil
			if err != nil {
				return err
			}
		case <-ticker.C:
		}
	}
}

// Keep draining while logs arrive; a quiet stream must not outlive the operation indefinitely.
func drainTaskLogs(logs <-chan error, activity <-chan struct{}, stop context.CancelFunc) error {
	idle := time.NewTimer(time.Second)
	defer idle.Stop()
	for {
		select {
		case err := <-logs:
			return err
		case <-activity:
			idle.Reset(time.Second)
		case <-idle.C:
			stop()
			if err := <-logs; err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		}
	}
}

func (application *app) streamTaskLogs(ctx context.Context, taskID string, activity chan<- struct{}) error {
	stream, err := application.client.tasks.TailOperationLogs(ctx, &controllerv1.TailOperationLogsRequest{Id: taskID})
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
		select {
		case activity <- struct{}{}:
		default:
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
