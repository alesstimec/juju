// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package api

import (
	"context"
	"net/http"
	"os"
	"runtime/debug"

	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/utils/v4"

	"github.com/juju/juju/api/base"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/internal/featureflag"
	jujuhttp "github.com/juju/juju/internal/http"
	"github.com/juju/juju/rpc"
	"github.com/juju/juju/rpc/params"
)

// NewUserPassLoginProvider returns a LoginProvider implementation that
// authenticates the entity with the given name and password. The nonce
// should be empty unless logging in as a machine agent.
func NewUserPassLoginProvider(
	tag names.Tag,
	password string,
	nonce string,
) *userPassLoginProvider {
	return &userPassLoginProvider{
		tag:      tag,
		password: password,
		nonce:    nonce,
	}
}

// NewLazyUserPassLoginProvider returns a LoginProvider that authenticates the
// entity with the given name and a password acquired lazily by getPassword
// when Login is first called. This allows the password prompt to be deferred
// until a local-user login is actually attempted, so that other login
// providers (for example OIDC) can succeed without triggering a prompt. The
// nonce should be empty unless logging in as a machine agent.
func NewLazyUserPassLoginProvider(
	tag names.Tag,
	getPassword func() (string, error),
	nonce string,
) *userPassLoginProvider {
	return &userPassLoginProvider{
		tag:         tag,
		getPassword: getPassword,
		nonce:       nonce,
	}
}

// userPassLoginProvider provides the default juju login provider that
// authenticates the entity with the given name and password. The nonce
// should be empty unless logging in as a machine agent.
type userPassLoginProvider struct {
	tag         names.Tag
	password    string
	getPassword func() (string, error)
	nonce       string
}

// resolvePassword returns the provider's password, acquiring it lazily via
// getPassword if no password was supplied at construction time. The acquired
// password is cached so that subsequent calls (for example AuthHeader on
// every HTTP request) do not re-prompt or return a different password.
func (p *userPassLoginProvider) resolvePassword() (string, error) {
	if p.getPassword == nil {
		return p.password, nil
	}
	if p.password != "" {
		return p.password, nil
	}
	pw, err := p.getPassword()
	if err != nil {
		return "", errors.Trace(err)
	}
	p.password = pw
	return pw, nil
}

// String returns a string representation of the user-pass login provider.
func (p *userPassLoginProvider) String() string {
	return "UserPassLoginProvider"
}

// AuthHeader implements the [LoginProvider.AuthHeader] method.
// Returns an HTTP header with basic auth if a user tag is provided.
// It reads the stored credentials only; a lazily acquired password is
// resolved and cached during Login, so this never re-prompts.
func (p *userPassLoginProvider) AuthHeader() (http.Header, error) {
	var requestHeader http.Header
	if p.tag != nil {
		requestHeader = jujuhttp.BasicAuthHeader(p.tag.String(), p.password)
	} else {
		requestHeader = make(http.Header)
	}
	if p.nonce != "" {
		requestHeader.Set(params.MachineNonceHeader, p.nonce)
	}
	return requestHeader, nil
}

// Login implements the LoginProvider.Login method.
//
// It authenticates as the entity with the given name and password.
// Subsequent requests on the state will act as that entity.
func (p *userPassLoginProvider) Login(ctx context.Context, caller base.APICaller) (*LoginResultParams, error) {
	// A user-pass login requires an identity. When no tag is set (for
	// example when the user has not yet been prompted for a username),
	// report missing credentials before resolving or prompting for a
	// password, so that callers can fall back to prompting for the
	// username rather than attempting an anonymous login.
	if p.tag == nil {
		return nil, errors.Trace(params.Error{
			Message: params.CodeNoCreds,
			Code:    params.CodeNoCreds,
		})
	}
	authTag := p.tag.String()

	password, err := p.resolvePassword()
	if err != nil {
		return nil, errors.Trace(err)
	}
	request := &params.LoginRequest{
		AuthTag:       authTag,
		Credentials:   password,
		Nonce:         p.nonce,
		CLIArgs:       utils.CommandString(os.Args...),
		ClientVersion: jujuversion.Current.String(),
	}
	// If we are in developer mode, add the stack location as user data to the
	// login request. This will allow the apiserver to connect connection ids
	// to the particular place that initiated the connection.
	if featureflag.Enabled(featureflag.DeveloperMode) {
		request.UserData = string(debug.Stack())
	}

	var result params.LoginResult
	err = caller.APICall(ctx, "Admin", 3, "", "Login", request, &result)
	if err != nil {
		if !params.IsRedirect(err) {
			return nil, errors.Trace(err)
		}

		if rpcErr, ok := errors.AsType[*rpc.RequestError](err); ok {
			var redirInfo params.RedirectErrorInfo
			err := rpcErr.UnmarshalInfo(&redirInfo)
			if err == nil && redirInfo.CACert != "" && len(redirInfo.Servers) != 0 {
				var controllerTag names.ControllerTag
				if redirInfo.ControllerTag != "" {
					if controllerTag, err = names.ParseControllerTag(redirInfo.ControllerTag); err != nil {
						return nil, errors.Trace(err)
					}
				}

				return nil, &RedirectError{
					Servers:         params.ToMachineHostsPorts(redirInfo.Servers),
					CACert:          redirInfo.CACert,
					ControllerTag:   controllerTag,
					ControllerAlias: redirInfo.ControllerAlias,
					FollowRedirect:  false, // user-action required
				}
			}
		}

		// We've been asked to redirect. Find out the redirection info.
		// If the rpc packet allowed us to return arbitrary information in
		// an error, we'd probably put this information in the Login response,
		// but we can't do that currently.
		var resp params.RedirectInfoResult
		if err := caller.APICall(ctx, "Admin", 3, "", "RedirectInfo", nil, &resp); err != nil {
			return nil, errors.Annotate(err, "cannot get redirect addresses")
		}
		return nil, &RedirectError{
			Servers:        params.ToMachineHostsPorts(resp.Servers),
			CACert:         resp.CACert,
			FollowRedirect: true, // JAAS-type redirect
		}
	}
	loginResult, err := NewLoginResultParams(result)
	if err != nil {
		return loginResult, err
	}
	// Edge case for username/password login. Ensure the result has a tag set.
	// Currently no tag is returned when performing a login as a machine rather than a user.
	// Ideally the server would respond with the tag used as part of the request.
	loginResult.EnsureTag(p.tag)
	return loginResult, nil
}

// RootAPI defines the root-level RPC calls available on a
// connection, used for testing the user-pass login provider.
type RootAPI interface {
	Admin(id string) (AdminAPI, error)
}

// AdminAPI defines the admin-level RPC calls available on a
// connection, used for testing the user-pass login provider.
type AdminAPI interface {
	Login(req params.LoginRequest) (params.LoginResult, error)
}
