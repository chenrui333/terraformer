package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type S3KeyGenerator struct {
	Service
}

func (g *S3KeyGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_s3_key"

	users, err := helpers.AllItems(g.unreadList, cloudAPIClient.UserManagementApi.UmUsersGet(context.TODO()), (*ionoscloud.Users).GetItems, (*ionoscloud.Users).GetLinks)
	if err != nil {
		return err
	}
	for _, user := range users {
		s3KeysResponse, _, err := cloudAPIClient.UserS3KeysApi.UmUsersS3keysGet(context.TODO(), *user.Id).Depth(1).Execute()
		if err != nil {
			return err
		}
		if s3KeysResponse.Items == nil {
			log.Printf("[WARNING] expected a response containing S3 keys but received 'nil' instead, skipping search for user with ID: %v.\n",
				*user.Id)
			g.unreadList()
			continue
		}
		for _, s3Key := range *s3KeysResponse.Items {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*s3Key.Id,
				*s3Key.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.UserID: *user.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
