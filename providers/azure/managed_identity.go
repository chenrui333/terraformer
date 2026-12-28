// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"errors"
	"net/url"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type managedIdentityGenerator struct {
	AzureService
}

const (
	identityKind   = "user_assigned_identity"
	federationKind = "federated_identity_credential"
	federationPath = "/federatedIdentityCredentials/"
)

type identityProperties struct {
	TenantID, ClientID, PrincipalID string
}

type federationProperties struct {
	Issuer, Subject string
	Audiences       []string
}

// User-assigned identities can be provisioned and owned by other Azure
// services (e.g. AKS). Require an explicit ID for each ownership decision.
func (g *managedIdentityGenerator) InitResources() error {
	api, err := g.inventory("Microsoft.ManagedIdentity/userAssignedIdentities", "2024-11-30")
	if err != nil {
		return err
	}
	tenant := g.Args["config"].(providerConfig).TenantID
	g.canonicalFilters(api, identityKind, "")
	g.canonicalFilters(api, federationKind, strings.Trim(federationPath, "/"))
	verified := make(map[string]bool)
	seen := make(map[string]bool)
	for _, f := range g.Filter {
		kind := f.ServiceName
		if f.FieldPath != "id" || (kind != identityKind && kind != federationKind) {
			continue
		}
		if tenant == "" {
			return importreport.WithReason(importreport.ReasonOperatorInput, importreport.Guidance("set ARM_TENANT_ID to verify managed identity ownership"))
		}
		for _, id := range f.AcceptableValues {
			key := strings.ToLower(id)
			if seen[key] || !g.selectedID(kind, id) {
				continue
			}
			seen[key] = true
			parent, child, federated := strings.Cut(id, federationPath)
			name := parent[strings.LastIndexByte(parent, '/')+1:]
			if !api.ownsParent(parent, name) || federated != (kind == federationKind) || (federated && !armSegment(child)) {
				return importreport.WithReason(importreport.ReasonOperatorInput, importreport.Guidance("managed_identity requires a full ARM ID in the configured subscription and resource group"))
			}
			if !verified[parent] {
				var identity struct {
					armItem[identityProperties]
					Location string
				}
				if err := api.get(api.endpoint(parent), &identity); err != nil {
					return err
				}
				p := identity.Properties
				if !strings.EqualFold(parent, identity.ID) || !strings.EqualFold(name, identity.Name) || identity.Location == "" ||
					p.ClientID == "" || p.PrincipalID == "" || !strings.EqualFold(tenant, p.TenantID) {
					return errors.New("incomplete managed identity or unexpected ARM identity scope")
				}
				verified[parent] = true
			}
			if federated {
				var credential armItem[federationProperties]
				if err := api.get(api.endpoint(id), &credential); err != nil {
					return err
				}
				if !strings.EqualFold(credential.ID, id) || !strings.EqualFold(credential.Name, child) {
					return errors.New("unexpected federated identity scope")
				}
				p := credential.Properties
				issuer, err := url.Parse(p.Issuer)
				if err != nil || issuer.Scheme != "https" || issuer.Hostname() == "" || issuer.User != nil || issuer.RawQuery != "" || issuer.Fragment != "" ||
					p.Subject == "" || len(p.Audiences) != 1 || p.Audiences[0] == "" {
					return importreport.WithReason(importreport.ReasonUnsupported, importreport.Guidance("federated identity requires a public HTTPS issuer, subject and one audience"))
				}
				name = child
			}
			g.appendARM(kind, id, name)
		}
	}
	return nil
}
