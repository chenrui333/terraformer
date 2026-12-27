package aws

import (
	"context"
	"errors"

	"github.com/aws/smithy-go"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
)

type AwsFacade struct { //nolint
	AWSService
	service terraformutils.ServiceGenerator
}

func (s *AwsFacade) SetProviderName(providerName string) {
	s.service.SetProviderName(providerName)
}

func (s *AwsFacade) SetVerbose(verbose bool) {
	s.service.SetVerbose(verbose)
}

func (s *AwsFacade) GetFilters() []terraformutils.ResourceFilter { return s.service.GetFilters() }

func (s *AwsFacade) ParseFilters(rawFilters []string) error {
	return s.service.ParseFilters(rawFilters)
}

func (s *AwsFacade) ParseFilter(rawFilter string) ([]terraformutils.ResourceFilter, error) {
	return s.service.ParseFilter(rawFilter)
}

func (s *AwsFacade) SetName(name string) {
	s.service.SetName(name)
}
func (s *AwsFacade) GetName() string {
	return s.service.GetName()
}

func (s *AwsFacade) CollectSkips(skips *importreport.Skips) {
	s.Service.CollectSkips(skips)
	s.service.CollectSkips(skips)
}

func (s *AwsFacade) InitialCleanup() {
	s.service.InitialCleanup()
}

func (s *AwsFacade) PostRefreshCleanup() {
	s.service.PostRefreshCleanup()
}

func (s *AwsFacade) GetArgs() map[string]interface{} {
	return s.service.GetArgs()
}
func (s *AwsFacade) SetArgs(args map[string]interface{}) {
	s.service.SetArgs(args)
}

func (s *AwsFacade) GetResources() []terraformutils.Resource {
	return s.service.GetResources()
}
func (s *AwsFacade) SetResources(resources []terraformutils.Resource) {
	s.service.SetResources(resources)
}

func (s *AwsFacade) InitResources() error {
	discover := s.service.InitResources
	if service, ok := s.service.(interface{ settleSkips(func() error) error }); ok {
		discover = func() error { return service.settleSkips(s.service.InitResources) }
	}
	err := discover()
	// Core inventory is not an optional regional add-on. Later pages and
	// attribute reads can fail even after successful initial enumeration.
	switch s.service.(type) {
	case *Ec2Generator, *SqsGenerator, *RDSGenerator:
		return err
	}
	// Only an explicit AWS response establishes service unavailability. DNS,
	// timeout and TLS errors can equally indicate a failed discovery request.
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorMessage() == "Unavailable Operation" {
		s.CountUnread(importreport.ReasonUnavailable, "")
		return nil
	}
	return err
}

func (s *AwsFacade) ApplyCredentialRules() error {
	return s.service.ApplyCredentialRules()
}

func (s *AwsFacade) PostConvertHook() error {
	return s.service.PostConvertHook()
}

func (s *AwsFacade) PostConvertHookContext(ctx context.Context) error {
	return terraformutils.PostConvert(ctx, s.service)
}

func (s *AwsFacade) ConfigureImportProvider(providerWrapper *providerwrapper.ProviderWrapper) error {
	if configurer, ok := s.service.(interface {
		ConfigureImportProvider(*providerwrapper.ProviderWrapper) error
	}); ok {
		return configurer.ConfigureImportProvider(providerWrapper)
	}
	return nil
}
