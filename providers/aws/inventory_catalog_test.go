// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestSharedVPCObservation(t *testing.T) {
	const caller = "111111111111"
	const owner = "222222222222"
	s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Region: "us-east-1", Account: caller,
		Collections: []inventory.Collection{{Type: "aws_vpc", Status: inventory.Complete}}}
	r := addObservation(&s.Collections[0], caller, "vpc-01234567", "", owner, false, nil)
	if s.Normalize() != nil || r.OwnerAccount != owner || r.Ownership != "external" {
		t.Fatal("shared VPC lost its owner scope")
	}
	for _, invalid := range []string{caller, "22222222222X", "123"} {
		r.OwnerAccount = invalid
		if s.Normalize() == nil {
			t.Fatal("accepted invalid foreign owner")
		}
	}
	r.OwnerAccount, r.Ownership = owner, "account"
	if s.Normalize() == nil {
		t.Fatal("accepted conflicting caller ownership")
	}
}

func TestInventoryEmptyPageContinuation(t *testing.T) {
	for _, kind := range InventoryTypes() {
		if _, ok := inventory.Lookup(kind); !ok {
			t.Fatalf("reader %s cannot be interpreted offline", kind)
		}
	}
	c := inventory.Collection{Status: inventory.Complete}
	denied := errors.New("denied on page two")
	cursor := "next"
	err := inventoryPages(t.Context(), &c, func(token *string) (*string, error) {
		if token == nil {
			return &cursor, nil
		}
		return nil, denied
	})
	if !errors.Is(err, denied) || c.Status != inventory.Incomplete {
		t.Fatalf("empty first page hid a later failure: %s %v", c.Status, err)
	}
}
