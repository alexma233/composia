package rpcutil

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
)

type bearerSubjectContextKey struct{}

func NewServerBearerAuthInterceptor(validate func(token string) (string, error)) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			info, _ := connect.CallInfoForServerContext(ctx)
			token, err := bearerToken(info.RequestHeader().Get("Authorization"))
			if err != nil {
				return connect.NewError(connect.CodeUnauthenticated, err.Error()).WithCause(err)
			}
			subject, err := validate(token)
			if err != nil {
				return connect.NewError(connect.CodeUnauthenticated, err.Error()).WithCause(err)
			}
			return next(context.WithValue(ctx, bearerSubjectContextKey{}, subject), spec, stream)
		}
	}
}

func NewStaticBearerAuthInterceptor(token string) connect.ClientInterceptor {
	return func(next connect.ClientFunc) connect.ClientFunc {
		return func(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
			info, _ := connect.CallInfoForClientContext(ctx)
			info.RequestHeader().Set("Authorization", "Bearer "+token)
			return next(ctx, spec)
		}
	}
}

func BearerSubject(ctx context.Context) (string, bool) {
	subject, ok := ctx.Value(bearerSubjectContextKey{}).(string)
	return subject, ok
}

func bearerToken(header string) (string, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", errors.New("missing Authorization header")
	}

	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", errors.New("invalid Authorization header")
	}

	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return "", errors.New("empty bearer token")
	}
	return token, nil
}
