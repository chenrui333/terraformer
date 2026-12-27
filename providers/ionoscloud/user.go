package ionoscloud

import (
	"context"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type UserGenerator struct {
	Service
}

func (g *UserGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_user"

	users, err := helpers.AllItems(g.unreadList, cloudAPIClient.UserManagementApi.UmUsersGet(context.TODO()), (*ionoscloud.Users).GetItems, (*ionoscloud.Users).GetLinks)
	if err != nil {
		return err
	}
	for _, user := range users {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*user.Id,
			*user.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
