package controller

import (
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
)

func rpcError(code connect.Code, err error) *connect.Error {
	result := connect.NewError(code, err.Error()).WithCause(err)
	switch {
	case errors.Is(err, repo.ErrRepoPathAlreadyExists):
		return editError(result, "EDIT_PATH_EXISTS")
	case errors.Is(err, repo.ErrEncryptedFileConflict):
		return editError(result, "EDIT_ENCRYPTED_CONFLICT")
	case errors.Is(err, errSecretsNotConfigured):
		return editError(result, "EDIT_MISSING_SECRETS")
	}
	return result
}

func editError(err *connect.Error, reason string) *connect.Error {
	detail, cause := connectproto.NewErrorDetail(&controllerv1.EditError{ReasonCode: reason})
	if cause != nil {
		return err
	}
	return err.WithDetail(detail)
}

func staleRevision(base, head string) *connect.Error {
	return editError(connect.Errorf(connect.CodeFailedPrecondition, "base_revision %q does not match current HEAD %q", base, head), "EDIT_STALE_REVISION")
}
