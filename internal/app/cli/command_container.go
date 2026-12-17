package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
)

func (application *app) containerLogsCommand() *cobra.Command {
	cmd := command("logs <container>", "Stream container logs", cobra.ExactArgs(1))
	fs := cmd.Flags()
	tail := fs.String("tail", "100", "number of lines or all")
	timestamps := fs.Bool("timestamps", false, "include timestamps")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		nodeID := strings.TrimSpace(cmd.Parent().Use)
		stream, err := application.client.dockerCommands.GetContainerLogs(application.ctx, &controllerv1.GetContainerLogsRequest{NodeId: nodeID, ContainerId: args[0], Tail: *tail, Timestamps: *timestamps})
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
	return cmd
}

func (application *app) containerActionCommand(actionName, short string) *cobra.Command {
	cmd := command(actionName+" <container>", short, cobra.ExactArgs(1))
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		nodeID := strings.TrimSpace(cmd.Parent().Use)
		action, err := containerActionFromName(actionName)
		if err != nil {
			return err
		}
		response, err := application.client.dockerCommands.RunContainerAction(application.ctx, &controllerv1.RunContainerActionRequest{NodeId: nodeID, ContainerId: args[0], Action: action})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func addExecFlags(cmd *cobra.Command) (*time.Duration, *uint64) {
	// Remote commands can take their own flags, even when the user omits "--".
	cmd.Flags().SetInterspersed(false)
	timeout := cmd.Flags().Duration("timeout", 30*time.Second, "non-interactive exec timeout")
	maxOutput := cmd.Flags().Uint64("max-output", 1024*1024, "maximum bytes per output stream")
	return timeout, maxOutput
}

func (application *app) containerExecCommand() *cobra.Command {
	cmd := command("exec [flags] <container> <command> [args...]", "Run a command in a container", cobra.MinimumNArgs(2))
	fs := cmd.Flags()
	tty := addBoolFlag(cmd, "tty", "t", "attach an interactive terminal")
	stdinFile := fs.String("stdin-file", "", "file to send to stdin; use - for standard input")
	timeout, maxOutput := addExecFlags(cmd)
	rows := fs.Uint32("rows", 24, "terminal rows for --tty")
	cols := fs.Uint32("cols", 80, "terminal columns for --tty")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		nodeID := strings.TrimSpace(cmd.Parent().Use)
		id, command := args[0], args[1:]
		if command[0] == "--" && cmd.ArgsLenAtDash() < 0 {
			command = command[1:]
			if len(command) == 0 {
				return fmt.Errorf("usage: %s", cmd.UseLine())
			}
		}
		if *tty {
			if strings.TrimSpace(*stdinFile) != "" {
				return errorsWithUsage("stdin-file cannot be used with --tty", cmd.UseLine())
			}
			return application.runContainerExecTTY(nodeID, id, command, *rows, *cols)
		}
		stdin, err := readExecStdin(*stdinFile)
		if err != nil {
			return err
		}
		return application.runExec("container", &controllerv1.RunContainerExecRequest{NodeId: nodeID, ContainerId: id, Command: command, Stdin: stdin, MaxOutputBytes: *maxOutput}, *timeout)
	}
	return cmd
}

func (application *app) runExec(resource string, request *controllerv1.RunContainerExecRequest, timeout time.Duration) error {
	timeoutSeconds, err := durationSeconds(timeout)
	if err != nil {
		return err
	}
	request.TimeoutSeconds = timeoutSeconds
	ctx, cancel := context.WithTimeout(application.ctx, localExecWaitTimeout(timeout))
	defer cancel()
	response, err := application.client.dockerCommands.RunContainerExec(ctx, request)
	if err != nil {
		return err
	}
	if application.isJSONOutput() {
		if err := application.printMessage(response); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprint(application.out, response.GetStdout()); err != nil {
			return err
		}
		if _, err := fmt.Fprint(application.errOut, response.GetStderr()); err != nil {
			return err
		}
	}
	if response.GetTimedOut() {
		return fmt.Errorf("%s exec timed out after %s", resource, timeout)
	}
	if response.GetExitCode() != 0 {
		return fmt.Errorf("%s exec exited with code %d", resource, response.GetExitCode())
	}
	return nil
}

func (application *app) runContainerExecTTY(nodeID, containerID string, command []string, rows, cols uint32) error {
	if termRows, termCols, ok := terminalSize(os.Stdout.Fd()); ok {
		rows = termRows
		cols = termCols
	}
	origin, err := controllerOrigin(application.cfg.addr)
	if err != nil {
		return err
	}
	request := &controllerv1.OpenContainerExecRequest{
		NodeId:      strings.TrimSpace(nodeID),
		ContainerId: containerID,
		Command:     command,
		Rows:        rows,
		Cols:        cols,
	}
	ctx, info := connect.NewClientContext(application.ctx)
	info.RequestHeader().Set("X-Composia-Web-Origin", origin)
	response, err := application.client.dockerCommands.OpenContainerExec(ctx, request)
	if err != nil {
		return err
	}
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	wsURL, err := containerExecWebsocketURL(application.cfg.addr, response.GetWebsocketPath())
	if err != nil {
		return err
	}
	dialHeaders := staticHTTPHeaders(application.cfg.headers)
	dialHeaders.Set("Origin", origin)
	conn, dialResponse, err := websocket.DefaultDialer.Dial(wsURL, dialHeaders)
	if dialResponse != nil && dialResponse.Body != nil {
		defer func() { _ = dialResponse.Body.Close() }()
	}
	if err != nil {
		if dialResponse != nil {
			body, _ := io.ReadAll(io.LimitReader(dialResponse.Body, 4096))
			bodyText := strings.TrimSpace(string(body))
			if bodyText != "" {
				return fmt.Errorf("attach container exec websocket: %w: %s: %s", err, dialResponse.Status, bodyText)
			}
			return fmt.Errorf("attach container exec websocket: %w: %s", err, dialResponse.Status)
		}
		return fmt.Errorf("attach container exec websocket: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return application.attachContainerExecWebsocket(conn)
}

func (application *app) attachContainerExecWebsocket(conn *websocket.Conn) error {
	fd := os.Stdin.Fd()
	state, rawErr := makeTerminalRaw(fd)
	if rawErr == nil {
		defer restoreTerminal(fd, state)
	}
	resizeCh, stopResize := subscribeTerminalResize()
	defer stopResize()

	var writeMu sync.Mutex
	writeMessage := func(messageType int, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteMessage(messageType, payload)
	}

	errCh := make(chan error, 2)
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buffer)
			if n > 0 {
				if writeErr := writeMessage(websocket.BinaryMessage, append([]byte(nil), buffer[:n]...)); writeErr != nil {
					errCh <- writeErr
					return
				}
			}
			if err != nil {
				if err == io.EOF {
					_ = writeMessage(websocket.TextMessage, []byte(`{"type":"close"}`))
					errCh <- nil
					return
				}
				errCh <- err
				return
			}
		}
	}()
	go func() {
		for {
			messageType, payload, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					errCh <- nil
					return
				}
				errCh <- err
				return
			}
			switch messageType {
			case websocket.BinaryMessage:
				if _, err := application.out.Write(payload); err != nil {
					errCh <- err
					return
				}
			case websocket.TextMessage:
				if done, err := handleExecWebsocketEvent(payload); done || err != nil {
					errCh <- err
					return
				}
			}
		}
	}()
	for {
		select {
		case <-application.ctx.Done():
			return application.ctx.Err()
		case <-resizeCh:
			if rows, cols, ok := terminalSize(os.Stdout.Fd()); ok {
				payload, err := json.Marshal(execResizeMessage{Type: "resize", Rows: rows, Cols: cols})
				if err != nil {
					return fmt.Errorf("marshal resize message: %w", err)
				}
				_ = writeMessage(websocket.TextMessage, payload)
			}
		case err := <-errCh:
			return err
		}
	}
}

type execResizeMessage struct {
	Type string `json:"type"`
	Rows uint32 `json:"rows"`
	Cols uint32 `json:"cols"`
}

type execWebsocketEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func handleExecWebsocketEvent(payload []byte) (bool, error) {
	var event execWebsocketEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		return false, fmt.Errorf("invalid container exec websocket event JSON: %w", err)
	}
	switch event.Type {
	case "ready":
		return false, nil
	case "closed":
		return true, nil
	case "error":
		if event.Message == "" {
			return true, errors.New("container exec websocket error")
		}
		return true, fmt.Errorf("container exec websocket error: %s", event.Message)
	default:
		return false, fmt.Errorf("unknown container exec websocket event type %q", event.Type)
	}
}

func readExecStdin(path string) ([]byte, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path) //nolint:gosec
}

func durationSeconds(duration time.Duration) (uint32, error) {
	if duration <= 0 {
		return 0, errors.New("timeout must be greater than 0")
	}
	seconds := duration / time.Second
	if duration%time.Second != 0 {
		seconds++
	}
	if seconds > time.Duration(^uint32(0)) {
		return 0, fmt.Errorf("timeout exceeds maximum uint32 seconds value %d", uint64(^uint32(0)))
	}
	return uint32(seconds), nil
}

func localExecWaitTimeout(remoteTimeout time.Duration) time.Duration {
	return remoteTimeout + 10*time.Second
}

func controllerOrigin(addr string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(addr))
	if err != nil {
		return "", err
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("controller address must include scheme and host")
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host), nil
}

func containerExecWebsocketURL(addr, path string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(addr))
	if err != nil {
		return "", err
	}
	switch parsed.Scheme {
	case "http":
		parsed.Scheme = "ws"
	case "https":
		parsed.Scheme = "wss"
	default:
		return "", fmt.Errorf("unsupported controller scheme %q", parsed.Scheme)
	}
	parsed.Path = path
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func containerActionFromName(name string) (controllerv1.ContainerAction, error) {
	switch name {
	case "start":
		return controllerv1.ContainerAction_CONTAINER_ACTION_START, nil
	case "stop":
		return controllerv1.ContainerAction_CONTAINER_ACTION_STOP, nil
	case actionRestart:
		return controllerv1.ContainerAction_CONTAINER_ACTION_RESTART, nil
	default:
		return controllerv1.ContainerAction_CONTAINER_ACTION_UNSPECIFIED, fmt.Errorf("unknown container action %q", name)
	}
}
