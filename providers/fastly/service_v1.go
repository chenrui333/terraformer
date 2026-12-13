// SPDX-License-Identifier: Apache-2.0

package fastly

import (
	"context"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/fastly/go-fastly/v19/fastly"
)

const (
	ServiceTypeVCL  = "vcl"
	ServiceTypeWasm = "wasm"
)

// ServiceV1Generator retains the service_v1 CLI group, not the old Terraform types.
type ServiceV1Generator struct {
	FastlyService
}

func (g *ServiceV1Generator) InitResources() error {
	if !g.selected("service_vcl", "") && !g.selected("service_compute", "") &&
		!g.selected("service_dictionary_items", "") && !g.selected("service_acl_entries", "") &&
		!g.selected("service_dynamic_snippet_content", "") {
		return nil
	}
	client, err := fastly.NewClient(g.Args["api_key"].(string))
	if err != nil {
		return err
	}
	g.client = client
	ctx := context.Background()
	pages := client.GetServices(ctx, &fastly.GetServicesInput{})
	for pages.HasNext() {
		services, err := pages.GetNext()
		if err != nil {
			return err
		}
		for _, service := range services {
			if err := g.loadService(ctx, service); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *ServiceV1Generator) loadService(ctx context.Context, service *fastly.Service) error {
	id := fastly.ToValue(service.ServiceID)
	if id == "" || strings.ContainsAny(id, "/@") || service.DeletedAt != nil {
		return nil
	}
	var resourceType string
	switch fastly.ToValue(service.Type) {
	case ServiceTypeVCL:
		resourceType = "service_vcl"
	case ServiceTypeWasm:
		resourceType = "service_compute"
	default:
		return nil
	}
	parent := g.selected(resourceType, id)
	dictionaries := g.selected("service_dictionary_items", id+"/")
	acls := resourceType == "service_vcl" && g.selected("service_acl_entries", id+"/")
	snippets := resourceType == "service_vcl" && g.selected("service_dynamic_snippet_content", id+"/")
	if !parent && !dictionaries && !acls && !snippets {
		return nil
	}

	latest, err := g.client.LatestVersion(ctx, &fastly.LatestVersionInput{ServiceID: id})
	if err != nil {
		return err
	}
	version := 0
	if latest != nil && latest.DeletedAt == nil {
		version = fastly.ToValue(latest.Number)
	}
	if parent {
		// Match upstream's ID@version importer. Read skips nested blocks without
		// imported, and follows the active version instead if activate is true.
		r := terraformutils.NewResource(id, id, "fastly_"+resourceType, "fastly",
			map[string]string{"imported": "true", "activate": "false"},
			[]string{`^(vcl|snippet)\.[0-9]+\.content$`}, nil)
		if version > 0 {
			v := strconv.Itoa(version)
			r.InstanceState.Attributes["cloned_version"] = v
			r.InstanceState.Meta = map[string]interface{}{"import_id": id + "@" + v}
		}
		g.Resources = append(g.Resources, r)
	}
	if version <= 0 {
		return nil
	}
	if dictionaries {
		list, err := g.client.ListDictionaries(ctx, &fastly.ListDictionariesInput{ServiceID: id, ServiceVersion: version})
		if err != nil {
			return err
		}
		for _, dict := range list {
			if dict.DeletedAt == nil && !fastly.ToValue(dict.WriteOnly) {
				g.addChild(id, fastly.ToValue(dict.DictionaryID), "service_dictionary_items", "dictionary_id")
			}
		}
	}
	if acls {
		list, err := g.client.ListACLs(ctx, &fastly.ListACLsInput{ServiceID: id, ServiceVersion: version})
		if err != nil {
			return err
		}
		for _, acl := range list {
			if acl.DeletedAt == nil {
				g.addChild(id, fastly.ToValue(acl.ACLID), "service_acl_entries", "acl_id")
			}
		}
	}
	if snippets {
		list, err := g.client.ListSnippets(ctx, &fastly.ListSnippetsInput{ServiceID: id, ServiceVersion: version})
		if err != nil {
			return err
		}
		for _, snippet := range list {
			if snippet.DeletedAt == nil && fastly.ToValue(snippet.Dynamic) == 1 {
				g.addChild(id, fastly.ToValue(snippet.SnippetID), "service_dynamic_snippet_content", "snippet_id")
			}
		}
	}
	return nil
}

func (g *ServiceV1Generator) addChild(serviceID, childID, resourceType, field string) {
	if childID == "" || strings.Contains(childID, "/") {
		return
	}
	id := serviceID + "/" + childID
	r := terraformutils.NewResource(id, id, "fastly_"+resourceType, "fastly",
		map[string]string{"service_id": serviceID, field: childID}, nil, nil)
	// Without these importer defaults Read deliberately clears the collection.
	switch resourceType {
	case "service_dictionary_items":
		r.InstanceState.Attributes["manage_items"] = "true"
		r.AllowEmptyValues = []string{`^items\.$`}
	case "service_acl_entries":
		r.InstanceState.Attributes["manage_entries"] = "true"
	case "service_dynamic_snippet_content":
		r.AllowEmptyValues = []string{`^content$`}
	}
	g.Resources = append(g.Resources, r)
}
