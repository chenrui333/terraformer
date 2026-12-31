package gcp

import (
	"context"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type GCPFacade struct { //nolint
	GCPService
	service terraformutils.ServiceGenerator
	retries *RetryBudget
}

func (s *GCPFacade) UseContext(ctx context.Context) {
	if service, ok := s.service.(interface{ UseContext(context.Context) }); ok {
		service.UseContext(withRetryBudget(ctx, s.retries))
	}
}

func (s *GCPFacade) SetProviderName(providerName string) {
	s.service.SetProviderName(providerName)
}

func (s *GCPFacade) SetVerbose(verbose bool) {
	s.service.SetVerbose(verbose)
}

func (s *GCPFacade) GetFilters() []terraformutils.ResourceFilter { return s.service.GetFilters() }

func (s *GCPFacade) ParseFilters(rawFilters []string) error {
	return s.service.ParseFilters(rawFilters)
}

func (s *GCPFacade) ParseFilter(rawFilter string) ([]terraformutils.ResourceFilter, error) {
	return s.service.ParseFilter(rawFilter)
}

func (s *GCPFacade) SetName(name string) {
	s.service.SetName(name)
}
func (s *GCPFacade) GetName() string {
	return s.service.GetName()
}

func (s *GCPFacade) CollectSkips(skips *importreport.Skips) {
	s.service.CollectSkips(skips)
}

func (s *GCPFacade) InitialCleanup() {
	s.service.InitialCleanup()
}

func (s *GCPFacade) PostRefreshCleanup() {
	s.service.PostRefreshCleanup()
}

func (s *GCPFacade) GetArgs() map[string]interface{} {
	return s.service.GetArgs()
}
func (s *GCPFacade) SetArgs(args map[string]interface{}) {
	s.service.SetArgs(args)
}

func (s *GCPFacade) GetResources() []terraformutils.Resource {
	return s.service.GetResources()
}
func (s *GCPFacade) SetResources(resources []terraformutils.Resource) {
	s.service.SetResources(resources)
}

func (s *GCPFacade) InitResources() error {
	if s.skipGlobalPass() {
		return nil
	}
	return explainOutage(s.service.InitResources())
}

func (s *GCPFacade) ApplyCredentialRules() error {
	return s.service.ApplyCredentialRules()
}

func (s *GCPFacade) PostConvertHook() error {
	if s.service.GetProviderName() != "google" {
		s.service.SetResources(s.applyCustomProviderType(s.service.GetResources(), s.service.GetProviderName()))
	}
	// Descriptions and filters can contain ${...}, which HCL would evaluate.
	// Escape them before a service adds its own references. IAM grants check
	// and escape their own fields.
	resources := s.service.GetResources()
	for i := range resources {
		if !strings.HasSuffix(resources[i].InstanceInfo.Type, "_iam_member") {
			terraformutils.EscapeResourceLiterals(resources[i : i+1])
		}
	}
	return s.service.PostConvertHook()
}
