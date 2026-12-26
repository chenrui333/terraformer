// SPDX-License-Identifier: Apache-2.0

package digitalocean

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/digitalocean/godo"
	"golang.org/x/oauth2"
)

type DigitalOceanService struct { //nolint
	terraformutils.Service
}

// PostRefreshCleanup adds the ID to addresses that several objects share.
// Droplets, snapshots and most other types need no unique name.
func (s *DigitalOceanService) PostRefreshCleanup() {
	s.Service.PostRefreshCleanup()
	s.separateAddresses(func(r *terraformutils.Resource) string { return r.ResourceName + "_" + r.InstanceState.ID })
}

// separateAddresses renames every object that shares its address with another.
// Call it after filtering: an address that is unique in the output must stay
// as it is, or Terraform plans to replace the object in an existing state.
func (s *DigitalOceanService) separateAddresses(name func(*terraformutils.Resource) string) {
	owners, shared := map[string]string{}, map[string]bool{}
	for _, r := range s.Resources {
		address := r.InstanceInfo.Id
		if id, ok := owners[address]; !ok {
			owners[address] = r.InstanceState.ID
		} else if id != r.InstanceState.ID {
			shared[address] = true
		}
	}
	for i := range s.Resources {
		if r := &s.Resources[i]; shared[r.InstanceInfo.Id] {
			r.ResourceName = name(r)
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
}

func (s *DigitalOceanService) generateClient() *godo.Client {
	tokenSource := &TokenSource{
		AccessToken: s.Args["token"].(string),
	}
	oauthClient := oauth2.NewClient(context.Background(), tokenSource)
	client := godo.NewClient(oauthClient)
	return client
}
