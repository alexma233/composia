package rpcutil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"connectrpc.com/connect/v2"
)

var reservedStaticHeaderNames = map[string]struct{}{
	"authorization":            {},
	"connect-protocol-version": {},
	"content-type":             {},
	"grpc-accept-encoding":     {},
	"grpc-encoding":            {},
	"grpc-timeout":             {},
	"te":                       {},
}

func NewStaticHeadersInterceptor(headers map[string]string) (connect.ClientInterceptor, error) {
	normalized, err := NormalizeStaticHeaders(headers)
	if err != nil {
		return nil, err
	}
	return func(next connect.ClientFunc) connect.ClientFunc {
		return func(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
			info, _ := connect.CallInfoForClientContext(ctx)
			for name, value := range normalized {
				if info.RequestHeader().Get(name) == "" {
					info.RequestHeader().Set(name, value)
				}
			}
			return next(ctx, spec)
		}
	}, nil
}

func NormalizeStaticHeaders(headers map[string]string) (map[string]string, error) {
	normalized := make(map[string]string, len(headers))
	for name, value := range headers {
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" {
			return nil, errors.New("custom header name must not be empty")
		}
		if value == "" {
			return nil, fmt.Errorf("custom header %q value must not be empty", name)
		}
		if !validHeaderName(name) {
			return nil, fmt.Errorf("custom header %q is invalid", name)
		}
		if _, reserved := reservedStaticHeaderNames[strings.ToLower(name)]; reserved {
			return nil, fmt.Errorf("custom header %q is reserved", name)
		}
		canonicalName := http.CanonicalHeaderKey(name)
		if _, exists := normalized[canonicalName]; exists {
			return nil, fmt.Errorf("custom header %q is duplicated", canonicalName)
		}
		normalized[canonicalName] = value
	}
	return normalized, nil
}

func validHeaderName(name string) bool {
	for _, char := range name {
		if char > 127 || !isTokenChar(byte(char)) { //nolint:gosec
			return false
		}
	}
	return true
}

func isTokenChar(char byte) bool {
	switch {
	case char >= '0' && char <= '9':
		return true
	case char >= 'A' && char <= 'Z':
		return true
	case char >= 'a' && char <= 'z':
		return true
	case strings.ContainsRune("!#$%&'*+-.^_`|~", rune(char)):
		return true
	default:
		return false
	}
}
