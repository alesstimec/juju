// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package common

import (
	"fmt"
	"io"

	"github.com/juju/errors"
)

func PermissionsMessage(writer io.Writer, command string) {
	const (
		perm  = "You do not have permission to %s."
		grant = `You may ask an administrator to grant you access with "juju grant".`
	)

	if command == "" {
		command = "complete this operation"
	}
	fmt.Fprintf(writer, "\n%s\n%s\n\n", fmt.Sprintf(perm, command), grant)
}

const missingModelNameMessage = `
juju: no model name was passed. See "juju %[1]s --help".

Did you mean:
	juju %[1]s <model name>`

// MissingModelNameError returns an error stating that the model name is missing
// and provides a better UX experience to the user.
func MissingModelNameError(cmdName string) error {
	return errors.Errorf(missingModelNameMessage[1:], cmdName)
}
