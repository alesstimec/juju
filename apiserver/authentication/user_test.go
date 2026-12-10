// Copyright 2014 Canonical Ltd. All rights reserved.
// Licensed under the AGPLv3, see LICENCE file for details.

package authentication_test

import (
	"testing"

	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/apiserver/authentication"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/core/permission"
	usertesting "github.com/juju/juju/core/user/testing"
	"github.com/juju/juju/domain/access/service"
	"github.com/juju/juju/internal/auth"
	jujutesting "github.com/juju/juju/juju/testing"
)

type userAuthenticatorSuite struct {
	jujutesting.ApiServerSuite
}

func TestUserAuthenticatorSuite(t *testing.T) {
	tc.Run(t, &userAuthenticatorSuite{})
}

func (s *userAuthenticatorSuite) TestMachineLoginFails(c *tc.C) {

	authenticator := &authentication.LocalUserAuthenticator{}
	_, err := authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag:     names.NewMachineTag("0"),
		Credentials: "I am a machine",
		Nonce:       "Ya nonce!",
	})
	c.Assert(err, tc.ErrorMatches, "invalid request")
}

func (s *userAuthenticatorSuite) TestUnitLoginFails(c *tc.C) {
	// Attempt unit login,
	authenticator := &authentication.LocalUserAuthenticator{}
	_, err := authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag:     names.NewUnitTag("vault/0"),
		Credentials: "I am a unit",
	})
	c.Assert(err, tc.ErrorMatches, "invalid request")
}

func (s *userAuthenticatorSuite) TestValidUserLogin(c *tc.C) {
	userService := s.ControllerDomainServices(c).Access()
	_, _, err := userService.AddUser(c.Context(), service.AddUserArg{
		Name:        usertesting.GenNewName(c, "bobbrown"),
		DisplayName: "Bob Brown",
		CreatorUUID: s.AdminUserUUID,
		Password:    new(auth.NewPassword("password")),
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        s.ControllerUUID,
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	authenticator := &authentication.LocalUserAuthenticator{
		UserService: s.ControllerDomainServices(c).Access(),
	}
	authenticatedTag, err := authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag:     names.NewUserTag("bobbrown"),
		Credentials: "password",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(authenticatedTag, tc.Equals, names.NewUserTag("bobbrown"))
}

func (s *userAuthenticatorSuite) TestDisabledUserLogin(c *tc.C) {
	userService := s.ControllerDomainServices(c).Access()
	name := usertesting.GenNewName(c, "bobbrown")
	_, _, err := userService.AddUser(c.Context(), service.AddUserArg{
		Name:        name,
		DisplayName: "Bob Brown",
		CreatorUUID: s.AdminUserUUID,
		Password:    new(auth.NewPassword("password")),
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        s.ControllerUUID,
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	err = userService.DisableUserAuthentication(c.Context(), name)
	c.Assert(err, tc.ErrorIsNil)

	authenticator := &authentication.LocalUserAuthenticator{
		UserService: s.ControllerDomainServices(c).Access(),
	}
	_, err = authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag:     names.NewUserTag("bobbrown"),
		Credentials: "password",
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrUnauthorized)
}

func (s *userAuthenticatorSuite) TestRemovedUserLogin(c *tc.C) {
	userService := s.ControllerDomainServices(c).Access()
	name := usertesting.GenNewName(c, "bobbrown")
	_, _, err := userService.AddUser(c.Context(), service.AddUserArg{
		Name:        name,
		DisplayName: "Bob Brown",
		CreatorUUID: s.AdminUserUUID,
		Password:    new(auth.NewPassword("password")),
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        s.ControllerUUID,
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	err = userService.RemoveUser(c.Context(), name)
	c.Assert(err, tc.ErrorIsNil)

	// User login
	authenticator := &authentication.LocalUserAuthenticator{
		UserService: s.ControllerDomainServices(c).Access(),
	}
	_, err = authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag:     names.NewUserTag("bobbrown"),
		Credentials: "password",
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrUnauthorized)
}

func (s *userAuthenticatorSuite) TestUserLoginWrongPassword(c *tc.C) {
	userService := s.ControllerDomainServices(c).Access()
	name := usertesting.GenNewName(c, "bobbrown")
	_, _, err := userService.AddUser(c.Context(), service.AddUserArg{
		Name:        name,
		DisplayName: "Bob Brown",
		CreatorUUID: s.AdminUserUUID,
		Password:    new(auth.NewPassword("password")),
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        s.ControllerUUID,
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	// User login
	authenticator := &authentication.LocalUserAuthenticator{
		UserService: s.ControllerDomainServices(c).Access(),
	}
	_, err = authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag:     names.NewUserTag(name.Name()),
		Credentials: "wrongpassword",
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrUnauthorized)
}
