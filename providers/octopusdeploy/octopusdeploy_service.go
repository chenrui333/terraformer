// SPDX-License-Identifier: Apache-2.0

package octopusdeploy

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	octopusdeploy "github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/core"
	"github.com/chenrui333/terraformer/terraformutils"
)

type OctopusDeployService struct { //nolint
	terraformutils.Service
}

// The SDK creates requests without a context, including the space lookup
// and each Page.Next request. Bind those requests to this discovery run.
type discoveryTransport struct {
	ctx context.Context
}

func (d discoveryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req.WithContext(d.ctx))
	if err != nil {
		return nil, err
	}
	// The SDK's JSON decoder treats a zero-length body as success before
	// inspecting the status. Do not mistake an empty 403 for an empty page.
	if resp.StatusCode >= http.StatusBadRequest && resp.ContentLength == 0 {
		_ = resp.Body.Close()
		return nil, &core.APIError{StatusCode: resp.StatusCode, ErrorMessage: resp.Status}
	}
	return resp, nil
}

func (s *OctopusDeployService) Client(ctx context.Context) (*octopusdeploy.Client, error) {
	octopusURL := s.Args["address"].(string)
	octopusAPIKey := s.Args["api_key"].(string)

	if octopusURL == "" || octopusAPIKey == "" {
		return nil, errors.New("set OCTOPUS_CLI_SERVER and OCTOPUS_CLI_API_KEY")
	}

	apiURL, err := url.Parse(octopusURL)
	if err != nil {
		return nil, err
	}

	httpClient := &http.Client{Transport: discoveryTransport{ctx: ctx}}
	client, err := octopusdeploy.NewClient(httpClient, apiURL, octopusAPIKey, "")
	if err != nil && ctx.Err() != nil {
		// Root discovery stringifies transport errors rather than wrapping.
		return nil, errors.Join(ctx.Err(), err)
	}
	return client, err
}
