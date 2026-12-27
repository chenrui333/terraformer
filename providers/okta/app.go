// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

// NOTE: The Okta SDK ListApplications() method does not support applications by type at this time. So
//
//	we have to create the application filter by our self.
type oktaApplicationSummary struct {
	ID         string
	Name       string
	Label      string
	SignOnMode string
}

func (s *OktaService) getApplications(ctx context.Context, client *okta.APIClient, signOnMode, resourceType string) ([]okta.ListApplications200ResponseInner, error) {
	apps, err := collectPages(client.ApplicationAPI.ListApplications(ctx).Execute())
	if err != nil {
		return nil, err
	}

	var filterApps []okta.ListApplications200ResponseInner
	for _, app := range apps {
		summary, ok := getApplicationSummary(app)
		if !ok || summary.SignOnMode != signOnMode {
			continue
		}
		if reason := unsupportedApplication(summary.Name); reason != "" {
			s.CountSkipped(reason, resourceType, summary.ID)
			continue
		}
		filterApps = append(filterApps, app)
	}
	return filterApps, nil
}

func getAllApplications(ctx context.Context, client *okta.APIClient) ([]okta.ListApplications200ResponseInner, error) {
	apps, err := collectPages(client.ApplicationAPI.ListApplications(ctx).Execute())
	if err != nil {
		return nil, err
	}

	var supportedApps []okta.ListApplications200ResponseInner
	for _, app := range apps {
		summary, ok := getApplicationSummary(app)
		if !ok {
			continue
		}
		if unsupportedApplication(summary.Name) == "" {
			supportedApps = append(supportedApps, app)
		}
	}

	return supportedApps, nil
}

// unsupportedApplication returns a reason for the applications that the Okta
// provider does not support.
func unsupportedApplication(name string) importreport.Reason {
	switch name {
	case "template_wsfed", "template_swa_two_page":
		return importreport.ReasonUnsupported
	case "okta_enduser", "okta_browser_plugin", "saasure":
		return importreport.ReasonProviderManaged
	}
	return ""
}

func getApplicationSummary(app okta.ListApplications200ResponseInner) (oktaApplicationSummary, bool) {
	switch {
	case app.AutoLoginApplication != nil:
		return applicationSummaryFromFields(
			app.AutoLoginApplication.GetId(),
			app.AutoLoginApplication.GetName(),
			app.AutoLoginApplication.GetLabel(),
			app.AutoLoginApplication.GetSignOnMode(),
		)
	case app.BasicAuthApplication != nil:
		return applicationSummaryFromFields(
			app.BasicAuthApplication.GetId(),
			app.BasicAuthApplication.GetName(),
			app.BasicAuthApplication.GetLabel(),
			app.BasicAuthApplication.GetSignOnMode(),
		)
	case app.BookmarkApplication != nil:
		return applicationSummaryFromFields(
			app.BookmarkApplication.GetId(),
			app.BookmarkApplication.GetName(),
			app.BookmarkApplication.GetLabel(),
			app.BookmarkApplication.GetSignOnMode(),
		)
	case app.BrowserPluginApplication != nil:
		return applicationSummaryFromFields(
			app.BrowserPluginApplication.GetId(),
			app.BrowserPluginApplication.GetName(),
			app.BrowserPluginApplication.GetLabel(),
			app.BrowserPluginApplication.GetSignOnMode(),
		)
	case app.OpenIdConnectApplication != nil:
		return applicationSummaryFromFields(
			app.OpenIdConnectApplication.GetId(),
			app.OpenIdConnectApplication.GetName(),
			app.OpenIdConnectApplication.GetLabel(),
			app.OpenIdConnectApplication.GetSignOnMode(),
		)
	case app.Saml11Application != nil:
		return applicationSummaryFromFields(
			app.Saml11Application.GetId(),
			app.Saml11Application.GetName(),
			app.Saml11Application.GetLabel(),
			app.Saml11Application.GetSignOnMode(),
		)
	case app.SamlApplication != nil:
		return applicationSummaryFromFields(
			app.SamlApplication.GetId(),
			app.SamlApplication.GetName(),
			app.SamlApplication.GetLabel(),
			app.SamlApplication.GetSignOnMode(),
		)
	case app.SecurePasswordStoreApplication != nil:
		return applicationSummaryFromFields(
			app.SecurePasswordStoreApplication.GetId(),
			app.SecurePasswordStoreApplication.GetName(),
			app.SecurePasswordStoreApplication.GetLabel(),
			app.SecurePasswordStoreApplication.GetSignOnMode(),
		)
	case app.WsFederationApplication != nil:
		return applicationSummaryFromFields(
			app.WsFederationApplication.GetId(),
			app.WsFederationApplication.GetName(),
			app.WsFederationApplication.GetLabel(),
			app.WsFederationApplication.GetSignOnMode(),
		)
	default:
		return oktaApplicationSummary{}, false
	}
}

func applicationSummaryFromFields(id, name, label, signOnMode string) (oktaApplicationSummary, bool) {
	if id == "" {
		return oktaApplicationSummary{}, false
	}
	return oktaApplicationSummary{
		ID:         id,
		Name:       name,
		Label:      label,
		SignOnMode: signOnMode,
	}, true
}
