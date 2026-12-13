// SPDX-License-Identifier: Apache-2.0

package opal

import (
	"fmt"
	"net/url"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/opalsecurity/opal-go"
)

type OpalService struct { //nolint
	terraformutils.Service
}

func (s *OpalService) newClient() (*opal.APIClient, error) {
	conf := opal.NewConfiguration()

	conf.DefaultHeader["Authorization"] = fmt.Sprintf("Bearer %s", s.GetArgs()["token"].(string))
	endpoint, err := url.JoinPath(s.GetArgs()["base_url"].(string), "v1")
	if err != nil {
		return nil, err
	}
	conf.Servers = opal.ServerConfigurations{{
		URL: endpoint,
	}}

	return opal.NewAPIClient(conf), nil
}
