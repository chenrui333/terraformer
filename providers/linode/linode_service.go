// SPDX-License-Identifier: Apache-2.0

package linode

import (
	"fmt"
	"net/http"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/linode/linodego/v3"
)

type LinodeService struct { //nolint
	terraformutils.Service
}

func (s *LinodeService) generateClient() (linodego.Client, error) {
	token, ok := s.Args["token"].(string)
	if !ok || token == "" {
		return linodego.Client{}, fmt.Errorf("linode: token arg is missing or not a string")
	}

	linodeClient, err := linodego.NewClient(newLinodeHTTPClient())
	if err != nil {
		return linodeClient, err
	}
	linodeClient.SetToken(token)
	// SDK debug logs response bodies and API error reasons, even when
	// Terraformer's own verbose diagnostics would withhold those details.
	linodeClient.SetDebug(false)
	// linodego accepts non-2xx JSON without an errors array as success.
	// A gateway denial must not look like an empty inventory.
	linodeClient.OnAfterResponse(func(resp *http.Response) error {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("linode: unexpected HTTP status %d", resp.StatusCode)
		}
		return nil
	})
	return linodeClient, nil
}

func newLinodeHTTPClient() *http.Client {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	}
	return &http.Client{Transport: transport.Clone()}
}
