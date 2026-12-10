// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"github.com/juju/tc"
	"gopkg.in/macaroon.v2"
)

// NewMacaroon returns a macaroon with the given id, suitable for use in
// tests that exercise macaroon handling (for example cross-model relation
// and secret macaroons, which are retained independently of login).
func NewMacaroon(id string) (*macaroon.Macaroon, error) {
	return macaroon.New(nil, []byte(id), "", macaroon.LatestVersion)
}

// MustNewMacaroon is like NewMacaroon but panics on error, for use in test
// setup.
func MustNewMacaroon(id string) *macaroon.Macaroon {
	mac, err := NewMacaroon(id)
	if err != nil {
		panic(err)
	}
	return mac
}

// MacaroonsEqual asserts that two macaroon slices are equal, comparing the
// id, signature and location of each macaroon.
func MacaroonsEqual(c *tc.C, ms1, ms2 []macaroon.Slice) {
	if len(ms1) != len(ms2) {
		c.Fatalf("length mismatch, %d vs %d", len(ms1), len(ms2))
	}
	for i := range ms1 {
		m1 := ms1[i]
		m2 := ms2[i]
		if len(m1) != len(m2) {
			c.Fatalf("length mismatch, %d vs %d", len(m1), len(m2))
		}
		for j := range m1 {
			MacaroonEquals(c, m1[j], m2[j])
		}
	}
}

// MacaroonEquals asserts that two macaroons are equal, comparing their id,
// signature and location.
func MacaroonEquals(c *tc.C, m1, m2 *macaroon.Macaroon) {
	c.Assert(m1.Id(), tc.DeepEquals, m2.Id())
	c.Assert(m1.Signature(), tc.DeepEquals, m2.Signature())
	c.Assert(m1.Location(), tc.Equals, m2.Location())
}
