// Copyright 2017 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package common_test

import (
	"bytes"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/cmd/juju/common"
	"github.com/juju/juju/internal/testhelpers"
)

type errorsSuite struct {
	testhelpers.IsolationSuite
}

func TestErrorsSuite(t *testing.T) {
	tc.Run(t, &errorsSuite{})
}

func (s *errorsSuite) TestPermissionsMessage(c *tc.C) {
	var buf bytes.Buffer
	common.PermissionsMessage(&buf, "bork")
	c.Assert(buf.String(), tc.Contains, `You do not have permission to bork.`)
	buf.Reset()
	common.PermissionsMessage(&buf, "")
	c.Assert(buf.String(), tc.Contains, `You do not have permission to complete this operation.`)
}
