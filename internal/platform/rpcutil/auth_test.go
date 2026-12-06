package rpcutil

import (
	"context"
	"errors"
	"io"
	"testing"

	"connectrpc.com/connect/v2"
)

func TestStaticBearerAuthInterceptorAddsAuthorizationHeader(t *testing.T) {
	interceptor := NewStaticBearerAuthInterceptor("secret-token")
	ctx, info := connect.NewClientContext(t.Context())
	_, err := interceptor(func(context.Context, connect.Spec) (connect.ClientStream, error) {
		if got := info.RequestHeader().Get("Authorization"); got != "Bearer secret-token" {
			t.Fatalf("Authorization = %q", got)
		}
		return nil, io.EOF
	})(ctx, connect.Spec{})
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestServerBearerAuthInterceptor(t *testing.T) {
	server := connect.NewServer(NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "secret-token" {
			return "", errors.New("bad token")
		}
		return "node-1", nil
	}))
	const procedure = "/test.Service/Authenticate"
	server.Register(connect.Method{Spec: connect.Spec{Procedure: procedure}, Handler: func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
		if subject, ok := BearerSubject(ctx); !ok || subject != "node-1" {
			t.Fatalf("BearerSubject = %q, %v", subject, ok)
		}
		return nil
	}})
	for _, header := range []string{"", "Bearer bad-token", "Bearer secret-token"} {
		info := new(connect.CallInfo)
		info.RequestHeader().Set("Authorization", header)
		err := server.Call(t.Context(), procedure, info, nil)
		if header == "Bearer secret-token" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("header %q: expected unauthenticated, got %v", header, err)
		}
	}
}

func TestBearerToken(t *testing.T) {
	t.Parallel()

	token, err := bearerToken(" Bearer secret-token ")
	if err != nil {
		t.Fatalf("bearerToken returned error: %v", err)
	}
	if token != "secret-token" {
		t.Fatalf("token = %q", token)
	}

	for _, header := range []string{"", "Basic token", "Bearer   "} {
		t.Run(header, func(t *testing.T) {
			t.Parallel()
			if _, err := bearerToken(header); err == nil {
				t.Fatalf("expected error for %q", header)
			}
		})
	}
}
