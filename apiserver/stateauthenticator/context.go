// Copyright 2015-2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package stateauthenticator

import (
	"context"
	"slices"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/names/v6"

	"github.com/juju/juju/apiserver/authentication"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	coremodel "github.com/juju/juju/core/model"
	corepermission "github.com/juju/juju/core/permission"
	coreuser "github.com/juju/juju/core/user"
	"github.com/juju/juju/internal/auth"
)

// AccessService defines a interface for interacting the users and permissions
// of a controller.
type AccessService interface {
	// GetUserByAuth returns the user with the given name and password.
	GetUserByAuth(ctx context.Context, name coreuser.Name, password auth.Password) (coreuser.User, error)

	// GetUserByName returns the user with the given name.
	GetUserByName(ctx context.Context, name coreuser.Name) (coreuser.User, error)

	// UpdateLastModelLogin updates the last login time for the user with the
	// given name.
	UpdateLastModelLogin(ctx context.Context, name coreuser.Name, modelUUID coremodel.UUID) error

	// ReadUserAccessLevelForTarget returns the user access level for the given
	// user on the given target. A NotValid error is returned if the subject
	// (user) string is empty, or the target is not valid. Any errors from the
	// state layer are passed through. If the access level of a user cannot be
	// found then [accesserrors.AccessNotFound] is returned.
	ReadUserAccessLevelForTarget(ctx context.Context, subject coreuser.Name, target corepermission.ID) (corepermission.Access, error)
}

// AgentAuthenticatorGetter is a getter for creating authenticators, which
// can create authenticators for a given state.
type AgentAuthenticatorGetter interface {
	// Authenticator returns an authenticator using the controller model.
	Authenticator() authentication.EntityAuthenticator

	// AuthenticatorForModel returns an authenticator for the given model.
	AuthenticatorForModel(authentication.AgentPasswordService) authentication.EntityAuthenticator
}

// authContext holds authentication context shared
// between all API endpoints.
type authContext struct {
	accessService AccessService

	clock           clock.Clock
	agentAuthGetter AgentAuthenticatorGetter
}

// newAuthContext creates a new authentication context for st.
func newAuthContext(
	accessService AccessService,
	agentAuthGetter AgentAuthenticatorGetter,
	ctxClock clock.Clock,
) *authContext {
	return &authContext{
		clock:           ctxClock,
		accessService:   accessService,
		agentAuthGetter: agentAuthGetter,
	}
}

// authenticatorForModel returns an authenticator.Authenticator for the API
// connection associated with the specified API server host and model.
func (ctxt *authContext) authenticatorForModel(serverHost string, agentPasswordService authentication.AgentPasswordService) authenticator {
	return authenticator{
		ctxt:               ctxt,
		serverHost:         serverHost,
		agentAuthenticator: ctxt.agentAuthGetter.AuthenticatorForModel(agentPasswordService),
	}
}

// authenticator returns an authenticator.Authenticator for the API
// connection associated with the specified API server host.
func (ctxt *authContext) authenticator(serverHost string) authenticator {
	return authenticator{
		ctxt:               ctxt,
		serverHost:         serverHost,
		agentAuthenticator: ctxt.agentAuthGetter.Authenticator(),
	}
}

// authenticator implements authenticator.Authenticator, delegating
// to the appropriate authenticator based on the tag kind.
type authenticator struct {
	ctxt               *authContext
	serverHost         string
	agentAuthenticator authentication.EntityAuthenticator
}

// Authenticate implements authentication.Authenticator
// by choosing the right kind of authentication for the given
// tag.
func (a authenticator) Authenticate(
	ctx context.Context,
	authParams authentication.AuthParams,
) (names.Tag, error) {
	auth, err := a.authenticatorForTag(ctx, authParams.AuthTag)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return auth.Authenticate(ctx, authParams)
}

// authenticatorForTag returns the authenticator appropriate
// to use for a login with the given possibly-nil tag.
func (a authenticator) authenticatorForTag(ctx context.Context, tag names.Tag) (authentication.EntityAuthenticator, error) {
	if tag == nil || tag.Kind() == names.UserTagKind {
		// Poorly written older controllers pass in an external user
		// when doing api calls to the target controller during migration,
		// so we need to check the user type.
		if tag != nil && tag.(names.UserTag).IsLocal() {
			return a.localUserAuth(), nil
		}
		// Non-local (external) users authenticate with an OIDC token,
		// handled by the JWT authenticator; there is no credential here
		// for this authenticator to check.
		return nil, errors.Trace(apiservererrors.ErrNoCreds)
	}
	// If the tag is not a user tag, it must be an agent tag, attempt to locate
	// it.
	// TODO (stickupkid): This should just be a switch. We don't need to loop
	// through all the agent tags, it's pointless.
	if slices.Contains(AgentTags, tag.Kind()) {
		return a.agentAuthenticator, nil
	}
	return nil, errors.Annotatef(apiservererrors.ErrBadRequest, "unexpected login entity tag")
}

// localUserAuth returns an authenticator that can authenticate logins for
// local users with their passwords.
func (a authenticator) localUserAuth() *authentication.LocalUserAuthenticator {
	return &authentication.LocalUserAuthenticator{
		UserService: a.ctxt.accessService,
	}
}
