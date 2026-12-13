package opsgenie

import (
	"github.com/opsgenie/opsgenie-go-sdk-v2/client"
	"github.com/opsgenie/opsgenie-go-sdk-v2/service"
	"github.com/opsgenie/opsgenie-go-sdk-v2/team"
	"github.com/opsgenie/opsgenie-go-sdk-v2/user"

	"github.com/chenrui333/terraformer/terraformutils"
)

type OpsgenieService struct { //nolint
	terraformutils.Service
}

func (s *OpsgenieService) config() *client.Config {
	return s.GetArgs()["config"].(*client.Config)
}

func (s *OpsgenieService) UserClient() (*user.Client, error) {
	return user.NewClient(s.config())
}

func (s *OpsgenieService) TeamClient() (*team.Client, error) {
	return team.NewClient(s.config())
}

func (s *OpsgenieService) ServiceClient() (*service.Client, error) {
	return service.NewClient(s.config())
}
