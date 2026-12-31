// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

type GCPService struct { //nolint
	terraformutils.Service
	ctx context.Context
}

// UseContext ends requests, and waits between them, with the command.
func (s *GCPService) UseContext(ctx context.Context) { s.ctx = ctx }

func (s *GCPService) context() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

func (s *GCPService) ParseFilters(raw []string) error {
	if err := s.Service.ParseFilters(raw); err != nil {
		return err
	}
	// ResourceFilter strips the provider prefix, but both variants emit
	// google_ resource types. Keep untyped filters applicable to all types.
	for i, filter := range s.Filter {
		name := filter.ServiceName
		if name == "" || name == "google_" {
			continue
		}
		if s.ProviderName == "google-beta" {
			if !strings.HasPrefix(name, "google_") {
				s.Filter[i].ServiceName = "google_" + name
			}
		} else {
			s.Filter[i].ServiceName = strings.TrimPrefix(name, "google_")
		}
	}
	return nil
}

func (s *GCPService) applyCustomProviderType(resources []terraformutils.Resource, providerName string) []terraformutils.Resource {
	editedResources := []terraformutils.Resource{}
	for _, r := range resources {
		r.Item["provider"] = providerName
		editedResources = append(editedResources, r)
	}
	return editedResources
}
