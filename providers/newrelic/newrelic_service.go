// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"encoding/base64"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/newrelic/newrelic-client-go/v2/pkg/alerts"
	"github.com/newrelic/newrelic-client-go/v2/pkg/config"
	"github.com/newrelic/newrelic-client-go/v2/pkg/nerdgraph"
	"github.com/newrelic/newrelic-client-go/v2/pkg/synthetics"
)

type NewRelicService struct { //nolint
	terraformutils.Service
}

// ParseFilters accepts full type names, as discovery does.
func (s *NewRelicService) ParseFilters(raw []string) error {
	if err := s.Service.ParseFilters(raw); err != nil {
		return err
	}
	s.ShortenFilterTypes("newrelic_")
	return nil
}

// apiClient holds the only SDK services that discovery uses. The SDK's
// aggregate client also links every other service and a JavaScript interpreter.
type apiClient struct {
	Alerts     alerts.Alerts
	NerdGraph  nerdgraph.NerdGraph
	Synthetics synthetics.Synthetics
}

func (s *NewRelicService) newClient() (*apiClient, error) {
	cfg := config.New()
	if err := cfg.Init([]config.ConfigOption{
		config.ConfigPersonalAPIKey(s.GetArgs()["apiKey"].(string)),
		config.ConfigRegion(s.GetArgs()["region"].(string)),
	}); err != nil {
		return nil, err
	}
	return &apiClient{
		Alerts:     alerts.New(cfg),
		NerdGraph:  nerdgraph.New(cfg),
		Synthetics: synthetics.New(cfg),
	}, nil
}

// entityGUID builds the ID that NerdGraph uses for an object of a list API.
func (s *NewRelicService) entityGUID(kind, id string) string {
	return base64.RawStdEncoding.EncodeToString(fmt.Appendf(nil, "%d|%s|%s", s.Args["accountID"], kind, id))
}
