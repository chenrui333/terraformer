// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// The pinned SDK has no service clients for Managed Identity, AKS or
// PostgreSQL Flexible Server. Use its ARM pipeline (including the selected
// cloud, credential and registration policy) for these read-only APIs.
type armInventory struct {
	client                                 *arm.Client
	subscription, group, provider, version string
}

func (az *AzureService) inventory(provider, version string) (*armInventory, error) {
	sub, group, credential, opts := az.getClientArgs()
	if !armSegment(sub) || (group != "" && !armSegment(group)) {
		return nil, importreport.Guidance("invalid ARM subscription or resource group")
	}
	client, err := arm.NewClient("github.com/chenrui333/terraformer/providers/azure", "v1.0.0", credential, opts)
	if err != nil {
		return nil, err
	}
	return &armInventory{client, sub, group, provider, version}, nil
}

func armSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\?#%`)
}

func (a *armInventory) collection(group string) string {
	path := "/subscriptions/" + a.subscription
	if group != "" {
		path += "/resourceGroups/" + group
	}
	return path + "/providers/" + a.provider
}

func (a *armInventory) ownsParent(id, name string) bool {
	parts := strings.Split(id, "/")
	return len(parts) == 9 && armSegment(parts[4]) && armSegment(name) &&
		(a.group == "" || strings.EqualFold(a.group, parts[4])) &&
		strings.EqualFold(id, a.collection(parts[4])+"/"+name)
}

// ARM echoes IDs in whatever casing a service stored (AKS lists node pools
// under "resourcegroups"), but AzureRM parses the static segments exactly.
// An empty collection means an ID of the inventoried type itself.
func (a *armInventory) canonical(id, collection string) string {
	parts := strings.Split(id, "/")
	if len(parts) < 9 {
		return id
	}
	out := "/subscriptions/" + parts[2] + "/resourceGroups/" + parts[4] + "/providers/" + a.provider + "/" + parts[8]
	if collection != "" && len(parts) == 11 {
		out += "/" + collection + "/" + parts[10]
	}
	if strings.EqualFold(out, id) {
		return out
	}
	return id
}

// Filters are compared with state IDs verbatim, so rewrite them alike.
func (az *AzureService) canonicalFilters(a *armInventory, kind, collection string) {
	for _, f := range az.Filter {
		if f.FieldPath == "id" && f.IsApplicable(kind) {
			for i, id := range f.AcceptableValues {
				f.AcceptableValues[i] = a.canonical(id, collection)
			}
		}
	}
}

func (a *armInventory) endpoint(path string) string {
	return strings.TrimRight(a.client.Endpoint(), "/") + path + "?api-version=" + a.version
}

func (a *armInventory) get(endpoint string, result any) error {
	req, err := runtime.NewRequest(context.Background(), http.MethodGet, endpoint)
	if err != nil {
		return err
	}
	resp, err := a.client.Pipeline().Do(req)
	if err != nil {
		return fmt.Errorf("reading %s: %w", a.provider, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("reading %s: %w", a.provider, runtime.NewResponseError(resp))
	}
	if err := runtime.UnmarshalAsJSON(resp, result); err != nil {
		return fmt.Errorf("invalid %s response", a.provider)
	}
	return nil
}

// Only the inventory fields below are needed. Never copy a discovery
// response (which can contain cluster or server credentials) into state.
type armItem[P any] struct {
	ID, Name   string
	Properties P
}

// A nil target list means enumerate. A non-nil empty list means that no
// ID survived the intersection; it must not turn into an unfiltered scan.
func walkARM[P any](a *armInventory, path string, ids []string, visit func(armItem[P]) error) error {
	if ids != nil {
		for _, id := range ids {
			var item armItem[P]
			if err := a.get(a.endpoint(id), &item); err != nil {
				return err
			}
			if !strings.EqualFold(item.ID, id) || !strings.EqualFold(item.Name, id[strings.LastIndexByte(id, '/')+1:]) {
				return fmt.Errorf("unexpected %s read scope", a.provider)
			}
			item.ID = id
			if err := visit(item); err != nil {
				return err
			}
		}
		return nil
	}
	first, err := url.Parse(a.endpoint(path))
	if err != nil {
		return err
	}
	parents := path == a.collection(a.group)
	seen := make(map[string]bool)
	for next := first.String(); next != ""; {
		u, err := url.Parse(next)
		if err != nil || u.Scheme != first.Scheme || !strings.EqualFold(u.Host, first.Host) || u.User != nil ||
			!samePath(u, first) || u.Fragment != "" || u.Query().Get("api-version") != a.version || seen[next] {
			return fmt.Errorf("invalid or repeated %s continuation", a.provider)
		}
		seen[next] = true
		var page struct {
			Value    []armItem[P]
			NextLink string
		}
		if err := a.get(next, &page); err != nil {
			return err
		}
		if page.Value == nil {
			return fmt.Errorf("missing %s inventory", a.provider)
		}
		for _, item := range page.Value {
			switch {
			case parents && a.ownsParent(item.ID, item.Name):
				item.ID = a.canonical(item.ID, "")
			case !parents && armSegment(item.Name) && strings.EqualFold(item.ID, path+"/"+item.Name):
				item.ID = path + "/" + item.Name
			default:
				return fmt.Errorf("unexpected %s inventory scope", a.provider)
			}
			if err := visit(item); err != nil {
				return err
			}
		}
		next = page.NextLink
	}
	return nil
}

// ARM may escape characters that are valid in a resource group name, such as
// parentheses. An escaped slash must not pass for a path separator.
func samePath(a, b *url.URL) bool {
	return strings.EqualFold(a.Path, b.Path) && strings.Count(a.EscapedPath(), "/") == strings.Count(b.EscapedPath(), "/")
}

// Group exact IDs by their verified parent before making any request.
// A non-ID sibling still needs the ordinary paginated parent scan.
type armTargets map[string]armParent

type armParent struct {
	id       string
	children []string
}

func (az *AzureService) targets(a *armInventory, kind, collection string, family ...string) (armTargets, error) {
	if !az.selectedType(kind, family...) {
		return armTargets{}, nil
	}
	az.canonicalFilters(a, kind, collection)
	for _, f := range az.Filter {
		if f.FieldPath != "id" || !f.IsApplicable(kind) {
			continue
		}
		targets := make(armTargets)
		for _, id := range f.AcceptableValues {
			if !az.selectedID(kind, id) {
				continue
			}
			parts := strings.Split(id, "/")
			parent, ok := strings.CutSuffix(id, "/"+collection+"/"+parts[len(parts)-1])
			if !ok || len(parts) != 11 || !armSegment(parts[10]) || !a.ownsParent(parent, parts[8]) {
				if f.ServiceName == "" {
					continue // Global IDs may belong to another type.
				}
				return nil, importreport.WithReason(importreport.ReasonOperatorInput, importreport.Guidance(kind+" requires an ARM ID in the selected subscription and resource group"))
			}
			key := strings.ToLower(parent)
			target := targets[key]
			if !slices.ContainsFunc(target.children, func(child string) bool { return strings.EqualFold(child, id) }) {
				target.id = parent
				target.children = append(target.children, id)
				targets[key] = target
			}
		}
		return targets, nil
	}
	return nil, nil
}

func (t armTargets) children(parent string) []string {
	if t == nil {
		return nil
	}
	if target, ok := t[strings.ToLower(parent)]; ok {
		return target.children
	}
	return []string{}
}

// explicit reports whether exact IDs select children of this parent.
func (t armTargets) explicit(parent string) bool {
	_, ok := t[strings.ToLower(parent)]
	return ok
}

func parentIDs(groups ...armTargets) []string {
	parents := []string{}
	seen := make(map[string]bool)
	for _, targets := range groups {
		if targets == nil {
			return nil
		}
		for key, target := range targets {
			if !seen[key] {
				parents = append(parents, target.id)
				seen[key] = true
			}
		}
	}
	slices.Sort(parents)
	return parents
}

// Messages name only what follows the subscription and resource group.
func armLabel(id string) string {
	return id[strings.LastIndex(id, "/providers/")+1:]
}

// ineligibleARM logs and counts an object that Terraform cannot own, and fails
// if an exact ID asked for it. The detail must not contain text from a response.
func (az *AzureService) ineligibleARM(reason importreport.Reason, kind, id, detail string, explicit bool) error {
	err := refuseARM(reason, id, detail, explicit)
	if err == nil {
		for _, f := range az.Filter {
			if f.FieldPath != "id" || !f.IsApplicable(kind) {
				continue
			}
			if i := slices.IndexFunc(f.AcceptableValues, func(value string) bool { return strings.EqualFold(value, id) }); i >= 0 {
				az.CountNamed(reason, "azurerm_"+kind, f.AcceptableValues[i])
				return nil
			}
		}
		az.CountObjects(reason, "azurerm_"+kind, 1)
	}
	return err
}

// ineligibleChildren is ineligibleARM for a parent whose children stay unread.
func (az *AzureService) ineligibleChildren(reason importreport.Reason, id, detail string, explicit bool, kinds ...string) error {
	err := refuseARM(reason, id, detail, explicit)
	if err == nil {
		for _, kind := range kinds {
			az.CountUnread(reason, "azurerm_"+kind)
		}
	}
	return err
}

func refuseARM(reason importreport.Reason, id, detail string, explicit bool) error {
	if explicit {
		return importreport.WithReason(reason, importreport.Guidance(fmt.Sprintf("selected %q cannot be imported: %s", armLabel(id), detail)))
	}
	log.Printf("Skipping %q: %s", armLabel(id), detail)
	return nil
}

// unsettledARM fails the import. Omitting an object that is only changing
// state would make Terraform plan to destroy it.
func unsettledARM(id string) error {
	return importreport.WithReason(importreport.ReasonNotReady, importreport.Guidance(fmt.Sprintf("%q is still changing state; retry the import later", armLabel(id))))
}

func (az *AzureService) appendARM(kind, id, name string) {
	label := fmt.Sprintf("%s_%x", name, sha256.Sum256([]byte(strings.ToLower(id))))
	az.AppendSimpleResource(id, label, "azurerm_"+kind)
}
