package rpcutil

import (
	"context"
	"errors"
	"io"
	"testing"

	"connectrpc.com/connect/v2"
)

func TestNormalizeStaticHeaders(t *testing.T) {
	t.Parallel()

	headers, err := NormalizeStaticHeaders(map[string]string{" cf-access-client-id ": " id "})
	if err != nil {
		t.Fatalf("NormalizeStaticHeaders returned error: %v", err)
	}
	if got := headers["Cf-Access-Client-Id"]; got != "id" {
		t.Fatalf("header = %q", got)
	}
}

func TestNormalizeStaticHeadersRejectsReservedHeader(t *testing.T) {
	t.Parallel()

	_, err := NormalizeStaticHeaders(map[string]string{"Authorization": "Bearer token"})
	if err == nil {
		t.Fatalf("expected reserved header error")
	}
}

func TestNormalizeStaticHeadersRejectsCanonicalDuplicates(t *testing.T) {
	t.Parallel()

	_, err := NormalizeStaticHeaders(map[string]string{"x-trace-id": "one", "X-Trace-Id": "two"})
	if err == nil {
		t.Fatalf("expected duplicate header error")
	}
}

func TestStaticHeadersInterceptor(t *testing.T) {
	interceptor, err := NewStaticHeadersInterceptor(map[string]string{"X-Trace-Id": "configured"})
	if err != nil {
		t.Fatal(err)
	}
	for _, initial := range []string{"", "existing"} {
		ctx, info := connect.NewClientContext(t.Context())
		info.RequestHeader().Set("X-Trace-Id", initial)
		_, err = interceptor(func(context.Context, connect.Spec) (connect.ClientStream, error) {
			want := initial
			if want == "" {
				want = "configured"
			}
			if got := info.RequestHeader().Get("X-Trace-Id"); got != want {
				t.Errorf("X-Trace-Id = %q, want %q", got, want)
			}
			return nil, io.EOF
		})(ctx, connect.Spec{})
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	}
}
