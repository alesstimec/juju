// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelcmd

import (
	"context"

	"github.com/juju/juju/api/jujuclient"
	"github.com/juju/juju/cmd/cmd"
)

func SetRunStarted(b interface {
	setRunStarted()
}) {
	b.setRunStarted()
}

func InitContexts(c *cmd.Context, b interface {
	initContexts(*cmd.Context)
}) {
	b.initContexts(c)
}

func SetModelRefresh(refresh func(context.Context, jujuclient.ClientStore, string) error, b interface {
	SetModelRefresh(refresh func(context.Context, jujuclient.ClientStore, string) error)
}) {
	b.SetModelRefresh(refresh)
}
