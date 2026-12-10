// Copyright 2014 Canonical Ltd. All rights reserved.
// Licensed under the AGPLv3, see LICENCE file for details.

package authentication

import (
	"context"

	"github.com/juju/errors"
	"github.com/juju/names/v6"

	apiservererrors "github.com/juju/juju/apiserver/errors"
	coreuser "github.com/juju/juju/core/user"
	usererrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/internal/auth"
	internallogger "github.com/juju/juju/internal/logger"
)

var logger = internallogger.GetLogger("juju.apiserver.authentication")

// UserService is the interface that wraps the methods required to
// authenticate a user.
type UserService interface {
	// GetUserByAuth returns the user with the given name and password.
	GetUserByAuth(ctx context.Context, name coreuser.Name, password auth.Password) (coreuser.User, error)
	// GetUserByName returns the user with the given name.
	GetUserByName(ctx context.Context, name coreuser.Name) (coreuser.User, error)
}

// LocalUserAuthenticator performs authentication for local users using
// their password.
type LocalUserAuthenticator struct {
	UserService UserService
}

var _ EntityAuthenticator = (*LocalUserAuthenticator)(nil)

// Authenticate authenticates the entity with the specified tag, and returns an
// error on authentication failure.
//
// A password must be supplied; empty credentials are rejected.
func (u *LocalUserAuthenticator) Authenticate(
	ctx context.Context, authParams AuthParams,
) (names.Tag, error) {
	// We know this is a user tag and can be nothing but. With those assumptions
	// made, we don't need a full AgentAuthenticator.
	userTag, ok := authParams.AuthTag.(names.UserTag)
	if !ok {
		return nil, errors.Errorf("invalid request")
	}
	if !userTag.IsLocal() {
		return nil, errors.Errorf("invalid request - expected local user")
	}

	if authParams.Credentials == "" {
		return nil, errors.Trace(apiservererrors.ErrNoCreds)
	}

	// We believe we've got a password, so we'll try to authenticate with it.
	// This will check the user service for the user, ensuring that the user
	// isn't disabled or deleted.
	user, err := u.UserService.GetUserByAuth(ctx, coreuser.NameFromTag(userTag), auth.NewPassword(authParams.Credentials))
	if errors.Is(err, usererrors.UserNotFound) || errors.Is(err, usererrors.UserUnauthorized) {
		logger.Debugf(ctx, "user %s not found", userTag.String())
		return nil, errors.Trace(apiservererrors.ErrUnauthorized)
	} else if err != nil {
		return nil, errors.Trace(err)
	} else if user.Disabled {
		return nil, errors.Trace(apiservererrors.ErrUnauthorized)
	}

	return userTag, nil
}
