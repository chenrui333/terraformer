// SPDX-License-Identifier: Apache-2.0

package fastly

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/fastly/go-fastly/v19/fastly"
)

type UserGenerator struct {
	FastlyService
}

func (g *UserGenerator) loadUsers(client *fastly.Client, customerID string) error {
	users, err := client.ListCustomerUsers(context.Background(), &fastly.ListCustomerUsersInput{CustomerID: customerID})
	if err != nil {
		return err
	}
	for _, user := range users {
		userID := fastly.ToValue(user.UserID)
		if userID == "" {
			continue
		}
		if user.DeletedAt != nil {
			g.CountSkipped(importreport.ReasonDeleted, "fastly_user", userID)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			userID,
			userID,
			"fastly_user",
			"fastly",
			[]string{}))
	}
	return nil
}

func (g *UserGenerator) InitResources() error {
	if !g.selected("user", "") {
		return nil
	}
	client, err := fastly.NewClient(g.Args["api_key"].(string))
	if err != nil {
		return err
	}

	return g.loadUsers(client, g.Args["customer_id"].(string))
}
