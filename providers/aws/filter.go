// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

func (s *AWSService) ParseFilters(rawFilters []string) error {
	if err := s.Service.ParseFilters(rawFilters); err != nil {
		return err
	}
	normalizeAWSResourceFilters(s.Filter)
	return nil
}

func (s *AWSService) ParseFilter(rawFilter string) ([]terraformutils.ResourceFilter, error) {
	filters, err := s.Service.ParseFilter(rawFilter)
	if err != nil {
		return nil, err
	}
	normalizeAWSResourceFilters(filters)
	return filters, nil
}

func shouldLoadAWSResourceForTypedFilters(filters []terraformutils.ResourceFilter, serviceNames ...string) bool {
	hasTypedFilter := false
	for _, filter := range filters {
		if filter.ServiceName == "" {
			continue
		}
		hasTypedFilter = true
		filterServiceName := normalizeAWSFilterServiceName(filter.ServiceName)
		for _, serviceName := range serviceNames {
			if filterServiceName == normalizeAWSFilterServiceName(serviceName) {
				return true
			}
		}
	}
	return !hasTypedFilter
}

func normalizeAWSResourceFilters(filters []terraformutils.ResourceFilter) {
	for i := range filters {
		filters[i].ServiceName = normalizeAWSFilterServiceName(filters[i].ServiceName)
	}
}

func normalizeAWSFilterServiceName(serviceName string) string {
	serviceName = strings.TrimPrefix(serviceName, "aws_")
	if serviceName == "transit_gateway" {
		return "ec2_transit_gateway"
	}
	return serviceName
}

// selectsAWSResource reports whether a service should discover any of kinds.
// Untyped filters need the full inventory, and typed filters for resources
// outside the service's family must not restrict it.
func selectsAWSResource(filters []terraformutils.ResourceFilter, family []string, kinds ...string) bool {
	restricted := false
	for _, filter := range filters {
		name := normalizeAWSFilterServiceName(filter.ServiceName)
		if name == "" || slices.Contains(kinds, name) {
			return true
		}
		restricted = restricted || slices.ContainsFunc(family, func(prefix string) bool {
			return strings.HasPrefix(name, prefix)
		})
	}
	return !restricted
}
