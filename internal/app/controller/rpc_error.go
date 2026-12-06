package controller

import "connectrpc.com/connect/v2"

func rpcError(code connect.Code, err error) *connect.Error {
	return connect.NewError(code, err.Error()).WithCause(err)
}
