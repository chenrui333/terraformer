// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	oktaV6 "github.com/okta/okta-sdk-golang/v6/okta"
	oktaV9 "github.com/okta/okta-sdk-golang/v9/okta"
	"github.com/okta/terraform-provider-okta/sdk"
)

type OktaService struct { //nolint
	terraformutils.Service
}

func (s *OktaService) orgURL() string {
	orgName := s.Args["org_name"].(string)
	baseURL := s.Args["base_url"].(string)
	return fmt.Sprintf("https://%v.%v", orgName, baseURL)
}

// Client retains the v6 API for callers using the exported service.
func (s *OktaService) Client() (context.Context, *oktaV6.APIClient, error) {
	config, err := oktaV6.NewConfiguration(
		oktaV6.WithOrgUrl(s.orgURL()),
		oktaV6.WithToken(s.Args["api_token"].(string)),
	)
	if err != nil {
		return nil, nil, err
	}
	client := oktaV6.NewAPIClient(config)

	return context.Background(), client, nil
}

func (s *OktaService) ClientV6() (context.Context, *oktaV6.APIClient, error) {
	return s.Client()
}

func (s *OktaService) discoveryClient() (context.Context, *oktaV9.APIClient, error) {
	config, err := oktaV9.NewConfiguration(
		oktaV9.WithOrgUrl(s.orgURL()),
		oktaV9.WithToken(s.Args["api_token"].(string)),
	)
	if err != nil {
		return nil, nil, err
	}
	return context.Background(), oktaV9.NewAPIClient(config), nil
}

func (s *OktaService) APISupplementClient() (context.Context, *sdk.APISupplement, error) {
	apiToken := s.Args["api_token"].(string)

	ctx, client, err := sdk.NewClient(
		context.Background(),
		sdk.WithOrgUrl(s.orgURL()),
		sdk.WithToken(apiToken),
	)
	if err != nil {
		return ctx, nil, err
	}

	apiSupplementClient := &sdk.APISupplement{
		RequestExecutor: client.CloneRequestExecutor(),
	}

	return ctx, apiSupplementClient, nil
}
