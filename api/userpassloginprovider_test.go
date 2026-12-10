// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package api_test

import (
	"fmt"
	"net/http"
	stdtesting "testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/api"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	apiservertesting "github.com/juju/juju/apiserver/testing"
	jujuversion "github.com/juju/juju/core/version"
	jujuhttp "github.com/juju/juju/internal/http"
	"github.com/juju/juju/internal/testing"
	jujutesting "github.com/juju/juju/juju/testing"
	"github.com/juju/juju/rpc/params"
)

type userPassLoginProviderSuite struct {
	testing.BaseSuite

	mockRootAPI  *MockRootAPI
	mockAdminAPI *MockAdminAPI
}

func TestUserPassLoginProviderSuite(t *stdtesting.T) {
	tc.Run(t, &userPassLoginProviderSuite{})
}

//go:generate go run github.com/canonical/gomock/mockgen -package api_test -destination api_mock_test.go github.com/juju/juju/api RootAPI,AdminAPI

func (s *userPassLoginProviderSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.mockRootAPI = NewMockRootAPI(ctrl)
	s.mockAdminAPI = NewMockAdminAPI(ctrl)
	s.mockRootAPI.EXPECT().Admin(gomock.Any()).Return(s.mockAdminAPI, nil).AnyTimes()

	return ctrl
}

func (s *userPassLoginProviderSuite) APIInfo() *api.Info {
	srv := apiservertesting.NewAPIServer(func(modelUUID string) (any, error) {
		var err error
		if modelUUID != "" && modelUUID != testing.ModelTag.Id() {
			err = fmt.Errorf("%w: %q", apiservererrors.UnknownModelError, modelUUID)
		}
		return s.mockRootAPI, err
	})
	s.AddCleanup(func(_ *tc.C) { srv.Close() })
	info := &api.Info{
		Addrs:          srv.Addrs,
		CACert:         testing.CACert,
		ControllerUUID: testing.ControllerTag.Id(),
		ModelTag:       testing.ModelTag,
	}
	return info
}

// TestUserPassProviderLogin verifies that the user-pass login provider
// authenticates with the supplied password.
func (s *userPassLoginProviderSuite) TestUserPassProviderLogin(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	s.mockAdminAPI.EXPECT().Login(gomock.Any()).DoAndReturn(func(lr params.LoginRequest) (params.LoginResult, error) {
		mc := tc.NewMultiChecker()
		mc.AddExpr("_.CLIArgs", tc.Ignore)
		c.Check(lr, mc, params.LoginRequest{
			AuthTag:       "user-admin",
			Credentials:   "dummy-secret",
			ClientVersion: jujuversion.Current.String(),
		})
		return params.LoginResult{
			ControllerTag: testing.ControllerTag.String(),
			ModelTag:      testing.ModelTag.String(),
			Servers:       [][]params.HostPort{},
			ServerVersion: jujuversion.Current.String(),
			PublicDNSName: "somewhere.example.com",
		}, nil
	})

	info := s.APIInfo()

	username := names.NewUserTag("admin")
	password := jujutesting.AdminSecret

	lp := api.NewUserPassLoginProvider(username, password, "")
	apiState, err := api.Open(c.Context(), &api.Info{
		Addrs:          info.Addrs,
		ControllerUUID: info.ControllerUUID,
		CACert:         info.CACert,
		ModelTag:       info.ModelTag,
	}, api.DialOpts{
		LoginProvider: lp,
	})
	c.Assert(err, tc.ErrorIsNil)
	defer apiState.Close()
	c.Check(err, tc.ErrorIsNil)
}

// TestUserPassProviderNilTag verifies that a provider with no tag reports
// missing credentials without prompting for a password, so that callers can
// fall back to prompting for a username.
func (s *userPassLoginProviderSuite) TestUserPassProviderNilTag(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	// The login call must never be reached: the provider must reject the
	// nil tag before attempting authentication.
	s.mockAdminAPI.EXPECT().Login(gomock.Any()).Times(0)

	password := jujutesting.AdminSecret

	lp := api.NewUserPassLoginProvider(nil, password, "")
	_, err := lp.Login(c.Context(), nil)
	c.Assert(err, tc.Satisfies, params.IsCodeNoCreds)
}

// A separate suite for tests that don't need to connect to a controller.
type userPassLoginProviderBasicSuite struct {
	testing.BaseSuite
}

func TestUserPassLoginProviderBasicSuite(t *stdtesting.T) {
	tc.Run(t, &userPassLoginProviderBasicSuite{})
}

func (s *userPassLoginProviderBasicSuite) TestUserPassProviderAuthHeader(c *tc.C) {
	userTag := names.NewUserTag("bob")
	password := "test-password"
	nonce := "test-nonce"
	header := jujuhttp.BasicAuthHeader(userTag.String(), password)
	header.Add(params.MachineNonceHeader, nonce)
	lp := api.NewUserPassLoginProvider(
		userTag,
		password,
		nonce,
	)
	got, err := lp.AuthHeader()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, header)
}

func (s *userPassLoginProviderBasicSuite) TestUserPassProviderAuthHeaderWithNilTag(c *tc.C) {
	password := "test-password"
	nonce := "test-nonce"
	header := http.Header{}
	header.Add(params.MachineNonceHeader, nonce)
	lp := api.NewUserPassLoginProvider(
		nil,
		password,
		nonce,
	)
	got, err := lp.AuthHeader()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, header)
}

// TestLazyUserPassProviderAuthHeaderDoesNotPrompt verifies that a lazily
// constructed provider does not acquire the password until Login is called,
// and that AuthHeader reads only the stored (cached) password thereafter.
func (s *userPassLoginProviderBasicSuite) TestLazyUserPassProviderAuthHeaderDoesNotPrompt(c *tc.C) {
	userTag := names.NewUserTag("bob")
	calls := 0
	getPassword := func() (string, error) {
		calls++
		return "test-password", nil
	}
	lp := api.NewLazyUserPassLoginProvider(userTag, getPassword, "")

	// Before login, no password has been acquired.
	c.Check(calls, tc.Equals, 0)

	// AuthHeader must not trigger the password callback; it reads the
	// stored credentials only, which are still empty.
	header, err := lp.AuthHeader()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(calls, tc.Equals, 0)
	expected := jujuhttp.BasicAuthHeader(userTag.String(), "")
	c.Check(header, tc.DeepEquals, expected)

	// The callback has still not been invoked.
	c.Check(calls, tc.Equals, 0)
}

// TestLazyUserPassProviderLoginCachesPassword verifies that a lazy provider
// acquires the password once during Login and reuses the cached value for
// repeated AuthHeader calls without prompting again.
func (s *userPassLoginProviderSuite) TestLazyUserPassProviderLoginCachesPassword(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	s.mockAdminAPI.EXPECT().Login(gomock.Any()).DoAndReturn(func(lr params.LoginRequest) (params.LoginResult, error) {
		c.Check(lr.Credentials, tc.Equals, "lazy-password")
		return params.LoginResult{
			ControllerTag: testing.ControllerTag.String(),
			ModelTag:      testing.ModelTag.String(),
			Servers:       [][]params.HostPort{},
			ServerVersion: jujuversion.Current.String(),
		}, nil
	})

	info := s.APIInfo()
	userTag := names.NewUserTag("admin")

	calls := 0
	getPassword := func() (string, error) {
		calls++
		return "lazy-password", nil
	}
	lp := api.NewLazyUserPassLoginProvider(userTag, getPassword, "")

	apiState, err := api.Open(c.Context(), &api.Info{
		Addrs:          info.Addrs,
		ControllerUUID: info.ControllerUUID,
		CACert:         info.CACert,
		ModelTag:       info.ModelTag,
	}, api.DialOpts{
		LoginProvider: lp,
	})
	c.Assert(err, tc.ErrorIsNil)
	defer apiState.Close()

	// The password was acquired exactly once during Login.
	c.Check(calls, tc.Equals, 1)

	// Repeated AuthHeader calls must not re-prompt.
	for range 3 {
		_, err := lp.AuthHeader()
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Check(calls, tc.Equals, 1)
}
