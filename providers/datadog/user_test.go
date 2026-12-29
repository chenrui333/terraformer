// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"testing"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV2"
)

// A user without roles used to get its handle as the ID. Version 4 of the
// provider asks only for IDs, so the user was missing in the output.
func TestUsersAreImportedByID(t *testing.T) {
	user := func(id, handle string, roles ...string) datadogV2.User {
		data := []datadogV2.RelationshipToRoleData{}
		for i := range roles {
			data = append(data, datadogV2.RelationshipToRoleData{Id: &roles[i]})
		}
		return datadogV2.User{
			Id: &id, Attributes: &datadogV2.UserAttributes{Handle: &handle},
			Relationships: &datadogV2.UserResponseRelationships{Roles: &datadogV2.RelationshipToRoles{Data: data}},
		}
	}
	resources := new(UserGenerator).createResources([]datadogV2.User{user("id-one", "one@example.com", "role"), user("id-two", "two@example.com")})
	for i, want := range []string{"id-one", "id-two"} {
		if got := resources[i].InstanceState.ID; got != want {
			t.Errorf("user %d: ID = %q, want %q", i, got, want)
		}
	}
}
