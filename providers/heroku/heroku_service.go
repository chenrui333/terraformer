// SPDX-License-Identifier: Apache-2.0

package heroku

import (
	"net/http"

	"github.com/chenrui333/terraformer/terraformutils"
	heroku "github.com/heroku/heroku-go/v6"
)

type HerokuService struct { //nolint
	terraformutils.Service
}

func (s *HerokuService) generateService() *heroku.Service {
	// Keep credentials local to this import. SDK debug dumps entire response
	// bodies, including error details that Terraformer withholds from logs.
	return heroku.NewService(&http.Client{Transport: &heroku.Transport{
		Password:  s.Args["api_key"].(string),
		Transport: http.DefaultTransport,
	}})
}
