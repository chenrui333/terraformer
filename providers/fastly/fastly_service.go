// SPDX-License-Identifier: Apache-2.0

package fastly

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/fastly/go-fastly/v19/fastly"
)

type FastlyService struct { //nolint
	terraformutils.Service
	client *fastly.Client
}

func (s *FastlyService) ParseFilters(raw []string) error {
	if err := s.Service.ParseFilters(raw); err != nil {
		return err
	}
	for i := range s.Filter {
		name := strings.TrimPrefix(s.Filter[i].ServiceName, "fastly_")
		if name == "service_v1" {
			// The CLI's service_v1=id filter addresses either kind of service.
			compute := s.Filter[i]
			compute.ServiceName = "service_compute"
			s.Filter = append(s.Filter, compute)
			name = "service_vcl"
		}
		s.Filter[i].ServiceName = name
	}
	return nil
}

// For child collections, scope is the service_id/ prefix of the import ID.
// InitialCleanup checks the exact ID after discovery.
func (s *FastlyService) selected(resourceType, scope string) bool {
	// The types of each service share their first word.
	group, _, _ := strings.Cut(resourceType, "_")
	restricted := false
	for _, f := range s.Filter {
		if !f.IsApplicable(resourceType) {
			other, _, _ := strings.Cut(f.ServiceName, "_")
			restricted = restricted || other == group
			continue
		}
		restricted = true
		if f.FieldPath != "id" || scope == "" {
			return true
		}
		for _, id := range f.AcceptableValues {
			if id == scope || (strings.HasSuffix(scope, "/") && strings.HasPrefix(id, scope)) {
				return true
			}
		}
	}
	return !restricted
}

func (s *FastlyService) PostConvertHook() error {
	var failures []error
	s.Resources = slices.DeleteFunc(s.Resources, func(r terraformutils.Resource) bool {
		if reason, detail := skipReason(r); reason != "" {
			log.Printf("fastly: skipping %s: %s", r.InstanceInfo.Id, detail)
			s.CountSkipped(reason, r.InstanceInfo.Type, r.InstanceState.ID)
			return true
		}
		// Fastly 10.5's ACL importer returns entry.#=0 even after Read
		// failed. Confirm emptiness with one record before claiming ownership.
		attrs := r.InstanceState.Attributes
		if r.InstanceInfo.Type == "fastly_service_acl_entries" && attrs["entry.#"] == "0" {
			page := s.client.GetACLEntries(context.Background(), &fastly.GetACLEntriesInput{
				ServiceID: attrs["service_id"], ACLID: attrs["acl_id"], PerPage: new(1),
			})
			entries, err := page.GetNext()
			if err != nil {
				failures = append(failures, &aclVerificationError{r.InstanceState.ID, err})
				return true
			}
			if len(entries) != 0 || page.HasNext() {
				log.Printf("fastly: skipping %s: could not verify empty ACL", r.InstanceInfo.Id)
				s.CountSkipped(importreport.ReasonIncompleteDiscovery, r.InstanceInfo.Type, r.InstanceState.ID)
				return true
			}
		}
		// Flatmap conversion drops an empty map even when empty values
		// inside the map are allowed. Never infer emptiness from a failed read.
		if r.InstanceInfo.Type == "fastly_service_dictionary_items" && attrs["items.%"] == "0" {
			if _, present := r.Item["items"]; !present {
				r.Item["items"] = map[string]interface{}{}
			}
		}
		escapeTemplates(r.Item)
		return false
	})
	return errors.Join(failures...)
}

// Keep the SDK cause available without writing response details to import reports.
type aclVerificationError struct {
	id  string
	err error
}

func (e *aclVerificationError) Error() string {
	msg := "fastly: could not verify empty ACL " + e.id
	var httpErr *fastly.HTTPError
	if errors.As(e.err, &httpErr) {
		return fmt.Sprintf("%s (HTTP %d)", msg, httpErr.StatusCode)
	}
	return msg
}

func (e *aclVerificationError) Unwrap() error { return e.err }

// Import fallback can return only the importer seed if Read failed. In
// particular, never hand Terraform an empty managed collection in that case.
func skipReason(r terraformutils.Resource) (reason importreport.Reason, detail string) {
	attrs := r.InstanceState.Attributes
	switch r.InstanceInfo.Type {
	case "fastly_service_vcl", "fastly_service_compute":
		if attrs["name"] == "" || attrs["imported"] == "true" {
			return importreport.ReasonIncompleteDiscovery, "service read incomplete"
		}
		if n := attrs["package.#"]; n != "" && n != "0" {
			return importreport.ReasonUnsupported, "Compute package content or filename must be supplied locally"
		}
	case "fastly_service_acl_entries":
		if attrs["entry.#"] == "" {
			return importreport.ReasonIncompleteDiscovery, "ACL entries unreadable"
		}
	case "fastly_service_dictionary_items":
		if attrs["items.%"] == "" || r.Item == nil {
			return importreport.ReasonIncompleteDiscovery, "dictionary items unreadable"
		}
	case "fastly_service_dynamic_snippet_content":
		if _, ok := r.Item["content"]; !ok {
			return importreport.ReasonIncompleteDiscovery, "snippet content unreadable"
		}
	case "fastly_tls_subscription":
		if attrs["domains.#"] == "" || attrs["domains.#"] == "0" || attrs["certificate_authority"] == "" {
			return importreport.ReasonIncompleteDiscovery, "incomplete TLS subscription"
		}
	case "fastly_tls_activation":
		if attrs["certificate_id"] == "" || attrs["domain"] == "" {
			return importreport.ReasonIncompleteDiscovery, "incomplete TLS activation"
		}
	case "fastly_user":
		if attrs["login"] == "" || attrs["name"] == "" {
			return importreport.ReasonIncompleteDiscovery, "incomplete user identity"
		}
		switch attrs["role"] {
		case "", "user", "billing", "engineer", "superuser":
		default:
			return importreport.ReasonUnsupported, "unsupported user role"
		}
	}
	return "", ""
}

// Fastly VCL, logging formats and dictionary values are literal strings, not
// Terraform expressions. Only transform configuration, never provider state.
func escapeTemplates(item map[string]interface{}) {
	for key, value := range item {
		switch v := value.(type) {
		case string:
			if strings.Contains(v, "${") || strings.Contains(v, "%{") {
				item[key] = strings.ReplaceAll(strings.ReplaceAll(v, "${", "$${"), "%{", "%%{")
			}
		case map[string]interface{}:
			escapeTemplates(v)
		case []interface{}:
			for _, entry := range v {
				if block, ok := entry.(map[string]interface{}); ok {
					escapeTemplates(block)
				}
			}
		}
	}
}
