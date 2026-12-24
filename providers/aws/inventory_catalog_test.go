// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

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
