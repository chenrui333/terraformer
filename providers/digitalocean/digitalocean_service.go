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

// InitialCleanup adds the ID to every address that several objects share.
// Droplets, snapshots and most other types need no unique name. An address
// that is unique in this import stays the same.
func (s *DigitalOceanService) InitialCleanup() {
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
			r.ResourceName += "_" + r.InstanceState.ID
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
	s.Service.InitialCleanup()
}

func (s *DigitalOceanService) generateClient() *godo.Client {
	tokenSource := &TokenSource{
		AccessToken: s.Args["token"].(string),
	}
	oauthClient := oauth2.NewClient(context.Background(), tokenSource)
	client := godo.NewClient(oauthClient)
	return client
}
