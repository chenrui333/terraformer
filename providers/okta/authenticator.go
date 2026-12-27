// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type AuthenticatorGenerator struct {
	OktaService
}

func (g AuthenticatorGenerator) createResources(authenticators []okta.ListAuthenticators200ResponseInner) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, authenticator := range authenticators {
		instance := authenticator.GetActualInstance()
		if instance == nil {
			continue
		}

		var resourceID, resourceName string
		switch inst := instance.(type) {
		case *okta.AuthenticatorKeyPassword:
			resourceID = inst.GetId()
			resourceName = normalizeResourceNameWithID(inst.GetName(), inst.GetId())
		case *okta.AuthenticatorKeyEmail:
			resourceID = inst.GetId()
			resourceName = normalizeResourceNameWithID(inst.GetName(), inst.GetId())
		case *okta.AuthenticatorKeyPhone:
			resourceID = inst.GetId()
			resourceName = normalizeResourceNameWithID(inst.GetName(), inst.GetId())
		case *okta.AuthenticatorKeyGoogleOtp:
			resourceID = inst.GetId()
			resourceName = normalizeResourceNameWithID(inst.GetName(), inst.GetId())
		case *okta.AuthenticatorKeyOktaVerify:
			resourceID = inst.GetId()
			resourceName = normalizeResourceNameWithID(inst.GetName(), inst.GetId())
		case *okta.AuthenticatorKeyWebauthn:
			resourceID = inst.GetId()
			resourceName = normalizeResourceNameWithID(inst.GetName(), inst.GetId())
		default:
			g.CountObjects(importreport.ReasonUnsupported, "okta_authenticator", 1)
			continue
		}

		resources = append(resources, terraformutils.NewSimpleResource(
			resourceID,
			resourceName,
			"okta_authenticator",
			"okta",
			[]string{},
		))
	}
	return resources
}

func (g *AuthenticatorGenerator) InitResources() error {
	ctx, client, err := g.Client()
	if err != nil {
		return err
	}

	authenticators, _, err := client.AuthenticatorAPI.ListAuthenticators(ctx).Execute()
	if err != nil {
		return err
	}

	g.Resources = g.createResources(authenticators)
	return nil
}
