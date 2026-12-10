// Copyright 2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package stateauthenticator

import (
	"context"
	"net/http"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/names/v6"

	"github.com/juju/juju/apiserver/authentication"
	"github.com/juju/juju/apiserver/common"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/httpcontext"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/user"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	internallogger "github.com/juju/juju/internal/logger"
	"github.com/juju/juju/rpc/params"
)

var logger = internallogger.GetLogger("juju.apiserver.stateauthenticator")

// AgentPasswordServiceGetter defines the methods required to get an
// AgentPasswordService for a model.
type AgentPasswordServiceGetter interface {
	// GetAgentPasswordServiceForModel returns a PasswordService for the given model.
	GetAgentPasswordServiceForModel(ctx context.Context, modelUUID model.UUID) (authentication.AgentPasswordService, error)
}

// AgentTags are those used by any Juju agent.
var AgentTags = []string{
	names.MachineTagKind,
	names.ControllerAgentTagKind,
	names.UnitTagKind,
	names.ApplicationTagKind,
	names.ModelTagKind,
}

// Authenticator is an implementation of httpcontext.Authenticator,
// using *state.State for authentication.
//
// This Authenticator only works with requests that have been handled
// by one of the httpcontext.*ModelHandler handlers.
type Authenticator struct {
	authContext *authContext

	agentPasswordServiceGetter          AgentPasswordServiceGetter
	controllerModelAgentPasswordService authentication.AgentPasswordService

	controllerModelUUID model.UUID
}

// MachineServiceGetter defines the methods required to get a MachineService
// for a model.
type MachineServiceGetter interface {
	// GetMachineServiceForModel returns a MachineService for the given model.
	GetMachineServiceForModel(ctx context.Context, modelUUID model.UUID) (MachineService, error)
}

// MachineService defines the methods required to determine if a machine is a
// controller machine.
type MachineService interface {
	// IsMachineController returns true if the machine is a controller machine.
	IsMachineController(ctx context.Context, name machine.Name) (bool, error)
}

// NewAuthenticator returns a new Authenticator using the given StatePool.
func NewAuthenticator(
	ctx context.Context,
	controllerModelUUID model.UUID,
	agentPasswordServiceGetter AgentPasswordServiceGetter,
	accessService AccessService,
	agentAuthGetter AgentAuthenticatorGetter,
	clock clock.Clock,
) (*Authenticator, error) {
	authContext := newAuthContext(
		accessService,
		agentAuthGetter,
		clock,
	)

	controllerModelAgentPasswordService, err := agentPasswordServiceGetter.GetAgentPasswordServiceForModel(ctx, controllerModelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}

	return &Authenticator{
		authContext: authContext,

		agentPasswordServiceGetter:          agentPasswordServiceGetter,
		controllerModelAgentPasswordService: controllerModelAgentPasswordService,

		controllerModelUUID: controllerModelUUID,
	}, nil
}

// Authenticate is part of the httpcontext.Authenticator interface.
func (a *Authenticator) Authenticate(req *http.Request) (authentication.AuthInfo, error) {
	modelUUID, valid := httpcontext.RequestModelUUID(req.Context())
	if !valid {
		return authentication.AuthInfo{}, errors.New("model UUID not found")
	}

	loginRequest, err := LoginRequest(req)
	if err != nil {
		return authentication.AuthInfo{}, errors.Trace(err)
	}

	authParams := authentication.AuthParams{
		Credentials: loginRequest.Credentials,
		Nonce:       loginRequest.Nonce,
	}
	if loginRequest.AuthTag != "" {
		authParams.AuthTag, err = names.ParseTag(loginRequest.AuthTag)
		if err != nil {
			return authentication.AuthInfo{}, errors.Trace(err)
		}
	}

	info, err := a.AuthenticateLoginRequest(req.Context(), req.Host, model.UUID(modelUUID), authParams)
	return info, errors.Trace(err)
}

// AuthenticateLoginRequest authenticates a LoginRequest.
func (a *Authenticator) AuthenticateLoginRequest(
	ctx context.Context,
	serverHost string,
	modelUUID model.UUID,
	authParams authentication.AuthParams,
) (authInfo authentication.AuthInfo, err error) {
	defer func() {
		if errors.Is(err, apiservererrors.ErrNoCreds) {
			err = errors.NewNotSupported(err, "")
		}
		if err == nil {
			authInfo.ModelTag = names.NewModelTag(modelUUID.String())
		}
	}()

	agentPasswordService, err := a.agentPasswordServiceGetter.GetAgentPasswordServiceForModel(ctx, modelUUID)
	if err != nil {
		return authentication.AuthInfo{}, errors.Trace(err)
	}

	authenticator := a.authContext.authenticatorForModel(serverHost, agentPasswordService)
	authInfo, err = a.checkCreds(ctx, modelUUID, authParams, authenticator, agentPasswordService)
	if err == nil {
		return authInfo, nil
	}

	if errors.Is(err, errors.NotProvisioned) {
		return authentication.AuthInfo{}, errors.Trace(err)
	}

	_, isMachineTag := authParams.AuthTag.(names.MachineTag)
	_, isControllerAgentTag := authParams.AuthTag.(names.ControllerAgentTag)

	// If you're a model worker api-caller using the model controller agent tag
	// to ask questions about the non-controller model that you're running in.
	if (isMachineTag || isControllerAgentTag) && a.controllerModelUUID != modelUUID {
		// Controller agents are allowed to log into any model.
		authenticator := a.authContext.authenticatorForModel(serverHost, a.controllerModelAgentPasswordService)

		var err2 error
		authInfo, err2 = a.checkCreds(ctx, modelUUID, authParams, authenticator, a.controllerModelAgentPasswordService)
		if err2 == nil && authInfo.Controller {
			err = nil
		}
	}
	if err != nil {
		return authentication.AuthInfo{}, errors.NewUnauthorized(err, "")
	}

	authInfo.Delegator = &PermissionDelegator{
		AccessService: a.authContext.accessService,
	}
	return authInfo, nil
}

func (a *Authenticator) checkCreds(
	ctx context.Context,
	modelUUID model.UUID,
	authParams authentication.AuthParams,
	authenticator authentication.EntityAuthenticator,
	agentPasswordService authentication.AgentPasswordService,
) (authentication.AuthInfo, error) {
	authenticatedTag, err := authenticator.Authenticate(ctx, authParams)
	if err != nil {
		return authentication.AuthInfo{}, errors.Trace(err)
	}

	authInfo := authentication.AuthInfo{
		Delegator: &PermissionDelegator{AccessService: a.authContext.accessService},
		Tag:       authenticatedTag,
	}

	switch authenticatedTag.Kind() {
	case names.UserTagKind:
		userTag := authenticatedTag.(names.UserTag)
		authInfo.IsExternallyAuthenticated = !userTag.IsLocal()

		// TODO (stickupkid): This is incorrect. We should only be updating the
		// last login time if they've been authorized (not just authenticated).
		// For now we'll leave it as is, but we should fix this.
		err = a.authContext.accessService.UpdateLastModelLogin(ctx, user.NameFromTag(userTag), modelUUID)
		if err != nil {
			logger.Warningf(ctx, "updating last login time for %v, %v", userTag, err)
		}

	case names.MachineTagKind:
		ctrl, err := agentPasswordService.IsMachineController(ctx, machine.Name(authenticatedTag.Id()))
		if err != nil && !errors.Is(err, machineerrors.MachineNotFound) {
			return authentication.AuthInfo{}, errors.Trace(err)
		}
		authInfo.Controller = ctrl

	case names.ControllerAgentTagKind:
		// If you're a controller agent, then we've already authenticated so
		// this must be true.
		authInfo.Controller = true
	}

	return authInfo, nil
}

// LoginRequest extracts basic auth login details from an http.Request.
//
// TODO(axw) we shouldn't be using params types here.
func LoginRequest(req *http.Request) (params.LoginRequest, error) {
	authHeader := req.Header.Get("Authorization")

	if authHeader == "" {
		return params.LoginRequest{}, nil
	}
	username, password, ok := req.BasicAuth()
	if !ok {
		// Invalid header format or no header provided.
		return params.LoginRequest{}, errors.NotFoundf("request format")
	}

	// Ensure that a sensible tag was passed.
	if _, err := names.ParseTag(username); err != nil {
		return params.LoginRequest{}, errors.Trace(err)
	}

	loginRequest := params.LoginRequest{
		AuthTag:     username,
		Credentials: password,
		Nonce:       req.Header.Get(params.MachineNonceHeader),
	}
	// Default client version to 2 since older 2.x clients
	// don't send this field.
	requestClientVersion := semversion.Number{Major: 2}
	if clientVersion, err := common.JujuClientVersionFromRequest(req); err == nil {
		requestClientVersion = clientVersion
	}
	loginRequest.ClientVersion = requestClientVersion.String()
	return loginRequest, nil
}
