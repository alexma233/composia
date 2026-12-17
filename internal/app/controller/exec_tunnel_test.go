package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/gorilla/websocket"
)

func TestContainerExecRequiresWebOriginHeader(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	execManager := newExecTunnelManager()
	links := &nodeLinks{}
	links.node("main").connect(t.Context())

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "web-admin", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterDockerCommandServiceHandler(rpcServer, &dockerCommandServer{
		db:          db,
		cfg:         &config.ControllerConfig{Nodes: []config.NodeConfig{{ID: "main"}}},
		execManager: execManager,
		links:       links,
	})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewDockerCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	_, err := client.OpenContainerExec(ctx, &controllerv1.OpenContainerExecRequest{NodeId: "main", ContainerId: "ctr"})
	if err == nil {
		t.Fatal("expected missing origin header to fail")
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", err)
	}
	if !strings.Contains(err.Error(), execWebOriginHeader) {
		t.Fatalf("expected error to mention %s, got %v", execWebOriginHeader, err)
	}
}

func TestContainerExecWebsocketRequiresAllowedOriginAndOneTimeToken(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	execManager := newExecTunnelManager()
	links := &nodeLinks{}
	links.node("main").connect(t.Context())

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "web-admin", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterDockerCommandServiceHandler(rpcServer, &dockerCommandServer{
		db:          db,
		cfg:         &config.ControllerConfig{Nodes: []config.NodeConfig{{ID: "main"}}},
		execManager: execManager,
		links:       links,
	})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	mux.HandleFunc(rpcutil.ControllerExecWSPath, execManager.handleWebsocket)
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewDockerCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	req := &controllerv1.OpenContainerExecRequest{NodeId: "main", ContainerId: "ctr"}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(execWebOriginHeader, "https://web.example.test")
	response, err := client.OpenContainerExec(ctx, req)
	if err != nil {
		t.Fatalf("open exec session: %v", err)
	}
	if strings.Contains(response.GetWebsocketPath(), response.GetSessionId()) {
		t.Fatalf("websocket path must not expose session id: %q", response.GetWebsocketPath())
	}
	if !strings.HasPrefix(response.GetWebsocketPath(), rpcutil.ControllerExecWSPath) {
		t.Fatalf("websocket path = %q, want prefix %q", response.GetWebsocketPath(), rpcutil.ControllerExecWSPath)
	}

	call, _, err := links.node("main").next(ctx, links.node("main").stream, nil)
	if err != nil || call.id != response.GetSessionId() || call.request.GetOpenExec().GetCommand()[0] != defaultExecShell {
		t.Fatalf("session not offered: %v, %v", call, err)
	}

	wsURL := websocketURL(httpServer.URL, response.GetWebsocketPath())
	biddenHeader := http.Header{}
	biddenHeader.Set("Origin", "https://evil.example.test")
	if conn, dialResponse, err := websocket.DefaultDialer.Dial(wsURL, biddenHeader); err == nil {
		_ = conn.Close()
		t.Fatal("expected websocket origin mismatch to fail")
	} else if dialResponse != nil && dialResponse.Body != nil {
		_ = dialResponse.Body.Close()
	}

	allowedHeader := http.Header{}
	allowedHeader.Set("Origin", "https://web.example.test")
	conn, dialResponse, err := websocket.DefaultDialer.Dial(wsURL, allowedHeader)
	if dialResponse != nil && dialResponse.Body != nil {
		defer func() { _ = dialResponse.Body.Close() }()
	}
	if err != nil {
		t.Fatalf("dial websocket with allowed origin: %v", err)
	}
	defer func() { _ = conn.Close() }()

	call.incoming <- &agentv1.NodeResult{Value: &agentv1.NodeResult_Ready{Ready: true}}
	var ready execWSEvent
	if err := conn.ReadJSON(&ready); err != nil {
		t.Fatalf("read ready event: %v", err)
	}
	if ready.Type != execKindReady {
		t.Fatalf("expected ready event, got %+v", ready)
	}
	if ready.Session != response.GetSessionId() {
		t.Fatalf("expected ready session %q, got %q", response.GetSessionId(), ready.Session)
	}

	if extraConn, dialResponse, err := websocket.DefaultDialer.Dial(wsURL, allowedHeader); err == nil {
		_ = extraConn.Close()
		t.Fatal("expected attach token to be single-use")
	} else if dialResponse != nil && dialResponse.Body != nil {
		_ = dialResponse.Body.Close()
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("input")); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(execWSControlMessage{Type: execKindResize, Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		select {
		case input := <-call.input:
			if i == 0 && string(input.GetStdin()) != "input" || i == 1 && (input.GetResize().GetRows() != 24 || input.GetResize().GetCols() != 80) {
				t.Fatalf("unexpected terminal frame %v", input)
			}
		case <-time.After(time.Second):
			t.Fatal("missing terminal frame")
		}
	}
	call.incoming <- &agentv1.NodeResult{Value: &agentv1.NodeResult_Output{Output: []byte("output")}}
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if kind, data, err := conn.ReadMessage(); err != nil || kind != websocket.BinaryMessage || string(data) != "output" {
		t.Fatalf("terminal output %q (%d): %v", data, kind, err)
	}
	_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))
	select {
	case <-call.done:
	case <-time.After(time.Second):
		t.Fatal("browser close did not cancel the node session")
	}
}

func TestUnclaimedTerminalNeverReportsReady(t *testing.T) {
	t.Parallel()
	manager := newExecTunnelManager()
	server := httptest.NewServer(http.HandlerFunc(manager.handleWebsocket))
	defer server.Close()
	link := (&nodeLinks{}).node("main")
	link.connect(t.Context())
	call, err := link.start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_OpenExec{OpenExec: &controllerv1.OpenContainerExecRequest{NodeId: "main"}}})
	if err != nil {
		t.Fatal(err)
	}
	token := manager.issueToken(t.Context(), call, server.URL)
	conn, resp, err := websocket.DefaultDialer.DialContext(t.Context(), websocketURL(server.URL, rpcutil.ControllerExecWSPath+token), http.Header{"Origin": {server.URL}})
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	call.close()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var event execWSEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != execKindError {
		t.Fatalf("terminal did not start; first event: %+v (%v)", event, err)
	}
}

func TestExecTunnelManagerExpiresUnusedAttachToken(t *testing.T) {
	t.Parallel()
	for _, sweep := range []bool{false, true} {
		manager := newExecTunnelManager()
		link := (&nodeLinks{}).node("main")
		link.connect(t.Context())
		call, err := link.start(&agentv1.NodeRequest{Method: &agentv1.NodeRequest_OpenExec{OpenExec: &controllerv1.OpenContainerExecRequest{NodeId: "main"}}})
		if err != nil {
			t.Fatal(err)
		}
		token := manager.issueToken(t.Context(), call, "https://web.example.test")
		manager.sessions[token].expires = time.Now().Add(-time.Second)
		if sweep {
			go manager.runSessionSweeper(t.Context(), time.Millisecond)
		} else if manager.reserveSessionAttach(token) != nil {
			t.Fatal("expired token permitted attach")
		}
		select {
		case <-call.done:
		case <-time.After(time.Second):
			t.Fatal("expired token did not close the node session")
		}
		if manager.reserveSessionAttach(token) != nil {
			t.Fatal("token was not removed")
		}
	}
}

func websocketURL(baseURL, path string) string {
	return "ws" + strings.TrimPrefix(baseURL, "http") + path
}

func controllerTestHeartbeat(nodeID string) store.NodeHeartbeat {
	return store.NodeHeartbeat{NodeID: nodeID, HeartbeatAt: time.Date(2026, 4, 12, 12, 0, 0, 0, time.UTC)}
}
