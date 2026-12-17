package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	execKindResize = "resize"
	execKindClose  = "close"
	execKindReady  = "ready"
	execKindError  = "error"
	execKindClosed = "closed"

	execAttachTokenTTL       = time.Minute
	execSessionSweepInterval = time.Second
	execWebOriginHeader      = "X-Composia-Web-Origin"
	defaultExecShell         = "/bin/sh"
)

// A terminal can outlive the request that opened it. Retain its owner for credential revocation.
type execTunnelManager struct {
	mu       sync.Mutex
	sessions map[string]*execSession
}

type execSession struct {
	call       *nodeCall
	origin     string
	expires    time.Time
	attaching  bool
	browser    *websocket.Conn
	credential controllerCredential
	subject    string
}

type execWSControlMessage struct {
	Type string `json:"type"`
	Rows uint32 `json:"rows,omitempty"`
	Cols uint32 `json:"cols,omitempty"`
}

type execWSEvent struct {
	Type    string `json:"type"`
	Message string `json:"message,omitempty"`
	Session string `json:"session_id,omitempty"`
}

func newExecTunnelManager() *execTunnelManager {
	return &execTunnelManager{sessions: make(map[string]*execSession)}
}

func (manager *execTunnelManager) runSessionSweeper(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			manager.mu.Lock()
			for token, session := range manager.sessions {
				if session.browser == nil && !session.available(now) {
					delete(manager.sessions, token)
					session.call.close()
				}
			}
			manager.mu.Unlock()
		}
	}
}

func (session *execSession) available(now time.Time) bool {
	select {
	case <-session.call.done:
		return false
	default:
		return now.Before(session.expires)
	}
}

func (manager *execTunnelManager) revokeSessions(credentials map[controllerCredential]string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	for token, s := range manager.sessions {
		if name, ok := credentials[s.credential]; !ok || name != s.subject {
			delete(manager.sessions, token)
			if s.browser != nil {
				_ = s.browser.Close()
			}
			s.call.close()
		}
	}
}

func (manager *execTunnelManager) issueToken(ctx context.Context, call *nodeCall, origin string) string {
	token := uuid.NewString()
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if ctx.Err() != nil {
		call.close()
		return ""
	}
	session := &execSession{call: call, origin: origin, expires: time.Now().Add(execAttachTokenTTL)}
	if owner, ok := ctx.Value(controllerCallKey{}).(*controllerCall); ok {
		session.credential, session.subject = owner.credential, owner.subject
	}
	manager.sessions[token] = session
	return token
}

func (manager *execTunnelManager) reserveSessionAttach(token string) *execSession {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	session := manager.sessions[token]
	if session == nil || session.attaching {
		return nil
	}
	if !session.available(time.Now()) {
		delete(manager.sessions, token)
		session.call.close()
		return nil
	}
	session.attaching = true
	return session
}

func (manager *execTunnelManager) handleWebsocket(w http.ResponseWriter, r *http.Request) {
	token := strings.Trim(strings.TrimPrefix(r.URL.Path, rpcutil.ControllerExecWSPath), "/")
	session := manager.reserveSessionAttach(token)
	if session == nil {
		http.NotFound(w, r)
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		origin, err := normalizeOrigin(r.Header.Get("Origin"))
		return err == nil && origin == session.origin
	}}
	conn, err := upgrader.Upgrade(w, r, nil)
	manager.mu.Lock()
	if err != nil {
		session.attaching = false
		manager.mu.Unlock()
		return
	}
	if manager.sessions[token] != session {
		manager.mu.Unlock()
		_ = conn.Close()
		return
	}
	session.browser = conn
	manager.mu.Unlock()
	defer func() {
		manager.mu.Lock()
		delete(manager.sessions, token)
		manager.mu.Unlock()
		_ = conn.Close()
	}()
	call := session.call
	defer call.close()
	ready := false

	readErr := make(chan error, 1)
	go func() { readErr <- readBrowserMessages(conn, call) }()
	for {
		select {
		case err := <-readErr:
			if err != nil && !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				_ = writeExecWSEvent(conn, execKindError, call.id, err.Error())
			}
			return
		case <-call.done:
			_ = writeExecWSEvent(conn, execKindError, call.id, "terminal connection lost")
			return
		case result := <-call.incoming:
			switch value := result.GetValue().(type) {
			case *agentv1.NodeResult_Ready:
				if !value.Ready || ready || writeExecWSEvent(conn, execKindReady, call.id, "") != nil {
					return
				}
				ready = true
			case *agentv1.NodeResult_Output:
				if !ready {
					_ = writeExecWSEvent(conn, execKindError, call.id, "terminal not ready")
					return
				}
				if err := conn.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
					return
				}
				if err := conn.WriteMessage(websocket.BinaryMessage, value.Output); err != nil {
					return
				}
			case *agentv1.NodeResult_Error:
				_ = writeExecWSEvent(conn, execKindError, call.id, value.Error.GetMessage())
				_ = writeExecWSEvent(conn, execKindClosed, call.id, "")
				return
			case *agentv1.NodeResult_Closed:
				if ready && value.Closed {
					_ = writeExecWSEvent(conn, execKindClosed, call.id, "")
				} else {
					_ = writeExecWSEvent(conn, execKindError, call.id, "terminal did not start")
				}
				return
			default:
				_ = writeExecWSEvent(conn, execKindError, call.id, "unexpected terminal response")
				return
			}
		}
	}
}

func readBrowserMessages(conn *websocket.Conn, call *nodeCall) error {
	conn.SetReadLimit(1 << 20)
	for {
		messageType, payload, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		input := &agentv1.OpenSessionResponse{Frame: &agentv1.OpenSessionResponse_Stdin{Stdin: payload}}
		var control execWSControlMessage
		if messageType == websocket.TextMessage && json.Unmarshal(payload, &control) == nil {
			switch control.Type {
			case execKindResize:
				input.Frame = &agentv1.OpenSessionResponse_Resize{Resize: &agentv1.TerminalSize{Rows: control.Rows, Cols: control.Cols}}
			case execKindClose:
				return nil
			}
		}
		select {
		case <-call.done:
			return nil
		case call.input <- input:
		default:
			return errors.New("exec session input queue is full")
		}
	}
}

func normalizeOrigin(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("origin must include scheme and host")
	}
	if parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("origin must not include path, query, or fragment")
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host), nil
}

func writeExecWSEvent(conn *websocket.Conn, kind, sessionID, message string) error {
	if err := conn.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	return conn.WriteJSON(execWSEvent{Type: kind, Message: message, Session: sessionID})
}

func (server *dockerCommandServer) OpenContainerExec(ctx context.Context, req *controllerv1.OpenContainerExecRequest) (*controllerv1.OpenContainerExecResponse, error) {
	if req.GetNodeId() == "" || req.GetContainerId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}
	info, _ := connect.CallInfoForServerContext(ctx)
	origin, err := normalizeOrigin(info.RequestHeader().Get(execWebOriginHeader))
	if err != nil {
		return nil, rpcError(connect.CodeInvalidArgument, fmt.Errorf("%s: %w", execWebOriginHeader, err))
	}
	if subject, ok := rpcutil.BearerSubject(ctx); !ok || strings.TrimSpace(subject) == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	if err := validateNodeForDockerQuery(ctx, server.db, server.cfg, req.GetNodeId()); err != nil {
		return nil, err
	}
	if server.execManager == nil || server.links == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "exec manager is not configured")
	}
	if len(req.GetCommand()) == 0 {
		req.Command = []string{defaultExecShell}
	}
	call, err := server.links.node(req.GetNodeId()).start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_OpenExec{OpenExec: req}})
	if err != nil {
		return nil, err
	}
	token := server.execManager.issueToken(ctx, call, origin)
	if token == "" {
		return nil, ctx.Err()
	}
	return &controllerv1.OpenContainerExecResponse{SessionId: call.id, WebsocketPath: rpcutil.ControllerExecWSPath + token}, nil
}
