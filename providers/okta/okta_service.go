// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	oktaV9 "github.com/okta/okta-sdk-golang/v9/okta"
	"github.com/okta/terraform-provider-okta/sdk"
)

type OktaService struct { //nolint
	terraformutils.Service
	ctx context.Context
}

// UseContext ends requests, and waits between them, with the command.
func (s *OktaService) UseContext(ctx context.Context) { s.ctx = ctx }

func (s *OktaService) context() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// withStatus keeps the status that discovery knows. The provider does not read it
// for each type, and a response for one object can miss it.
func withStatus(id, name, kind, status string) terraformutils.Resource {
	r := terraformutils.NewResource(id, name, kind, "okta", map[string]string{"status": status}, []string{}, map[string]any{})
	if status != "" {
		r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyDiscovered: map[string]string{"status": status}}
	}
	return r
}

// skipUnknownStatus leaves out objects if neither discovery nor the provider knows
// their status. The provider would use its default ACTIVE and activate them.
func (s *OktaService) skipUnknownStatus() {
	s.Resources = slices.DeleteFunc(s.Resources, func(r terraformutils.Resource) bool {
		if r.InstanceState.Attributes["status"] != "" {
			return false
		}
		s.CountSkipped(importreport.ReasonUnsupported, r.InstanceInfo.Type, r.InstanceState.ID)
		return true
	})
}

func (s *OktaService) orgURL() string {
	orgName := s.Args["org_name"].(string)
	baseURL := s.Args["base_url"].(string)
	return fmt.Sprintf("https://%v.%v", orgName, baseURL)
}

// waitForRateLimit makes the v9 client wait until Okta's limit, which counts the
// requests of one minute, starts again. By default that client only fails. The
// OKTA_CLIENT_RATE_LIMIT_* variables of the SDK still win, also with 0. A 0 in
// its okta.yaml file looks like a missing value.
func waitForRateLimit(c *oktaV9.Configuration) {
	limit := &c.Okta.Client.RateLimit
	if _, set := os.LookupEnv("OKTA_CLIENT_RATE_LIMIT_MAX_RETRIES"); !set && limit.MaxRetries == 0 {
		limit.MaxRetries = 3
	}
	if _, set := os.LookupEnv("OKTA_CLIENT_RATE_LIMIT_MAX_BACKOFF"); !set && limit.MaxBackoff == 0 {
		limit.MaxBackoff = 90 // seconds
	}
}

// Client returns the same v9 client used for discovery.
func (s *OktaService) Client() (context.Context, *oktaV9.APIClient, error) {
	config, err := oktaV9.NewConfiguration(
		oktaV9.WithOrgUrl(s.orgURL()),
		oktaV9.WithToken(s.Args["api_token"].(string)),
		waitForRateLimit,
	)
	if err != nil {
		return nil, nil, err
	}
	// The SDK reads the pages after the first one with this context, and takes
	// the token from it.
	config.Context = context.WithValue(s.context(), oktaV9.ContextAPIKeys, config.Context.Value(oktaV9.ContextAPIKeys))
	return s.context(), oktaV9.NewAPIClient(config), nil
}

func (s *OktaService) APISupplementClient() (context.Context, *sdk.APISupplement, error) {
	apiToken := s.Args["api_token"].(string)

	ctx, client, err := sdk.NewClient(
		s.context(),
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
