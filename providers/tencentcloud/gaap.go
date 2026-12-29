// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	gaap "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/gaap/v20180529"
)

type GaapGenerator struct {
	TencentCloudService
}

// Only the ID of a domain names its listener. No ID names the proxy.
var proxyKinds = terraformutils.Kind{Name: "gaap_proxy", Below: []terraformutils.Kind{
	{Name: "gaap_layer4_listener"},
	{Name: "gaap_layer7_listener", Below: []terraformutils.Kind{
		{Name: "gaap_http_domain", Below: []terraformutils.Kind{{Name: "gaap_http_rule"}}, Under: func(id string, path []string) bool {
			return len(path) == 1 || strings.HasPrefix(id, path[1]+"+")
		}},
	}},
}}

func (g *GaapGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := gaap.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	if err := g.loadProxy(client); err != nil {
		return err
	}
	if err := g.loadRealServer(client); err != nil {
		return err
	}
	if err := g.loadCertificate(client); err != nil {
		return err
	}

	return nil
}

func (g *GaapGenerator) loadProxy(client *gaap.Client) error {
	proxies := g.Selection(proxyKinds)
	if !proxies.Reads() {
		return nil
	}
	request := gaap.NewDescribeProxiesRequest()
	if ids, all := proxies.IDs(); !all {
		request.InstanceIds = common.StringPtrs(ids)
	}

	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.ProxyInfo, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeProxies(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.ProxySet...)
		if len(response.Response.ProxySet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.ProxyId,
			*instance.ProxyName+"_"+*instance.ProxyId,
			"tencentcloud_gaap_proxy",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(proxies, resource)

		if listeners := proxies.Below("gaap_layer7_listener", *instance.ProxyId); listeners.Reads() {
			if err := g.loadHTTPListener(client, listeners, *instance.ProxyId, resource.ResourceName); err != nil {
				return err
			}
			if err := g.loadHTTPSListener(client, listeners, *instance.ProxyId, resource.ResourceName); err != nil {
				return err
			}
		}
		if listeners := proxies.Below("gaap_layer4_listener", *instance.ProxyId); listeners.Reads() {
			if err := g.loadTCPListener(client, listeners, *instance.ProxyId, resource.ResourceName); err != nil {
				return err
			}
			if err := g.loadUDPListener(client, listeners, *instance.ProxyId, resource.ResourceName); err != nil {
				return err
			}
		}
	}

	return nil
}

func (g *GaapGenerator) loadRealServer(client *gaap.Client) error {
	servers := g.Selection(terraformutils.Kind{Name: "gaap_realserver"})
	if !servers.Reads() {
		return nil
	}
	request := gaap.NewDescribeRealServersRequest()
	var projectID int64 = -1
	request.ProjectId = &projectID

	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.BindRealServerInfo, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeRealServers(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.RealServerSet...)
		if len(response.Response.RealServerSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.RealServerId,
			*instance.RealServerName+"_"+*instance.RealServerId,
			"tencentcloud_gaap_realserver",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(servers, resource)
	}

	return nil
}

func (g *GaapGenerator) loadHTTPListener(client *gaap.Client, listeners terraformutils.Selection, proxyID, resourceName string) error {
	request := gaap.NewDescribeHTTPListenersRequest()
	request.ProxyId = &proxyID
	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.HTTPListener, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeHTTPListeners(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.ListenerSet...)
		if len(response.Response.ListenerSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.ListenerId,
			*instance.ListenerName+"_"+*instance.ListenerId,
			"tencentcloud_gaap_layer7_listener",
			"tencentcloud",
			map[string]string{"proxy_id": proxyID},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["proxy_id"] = "${tencentcloud_gaap_proxy." + resourceName + ".id}"
		g.Emit(listeners, resource)

		if !listeners.Visits(*instance.ListenerId) {
			continue
		}
		if err := g.loadDomain(client, listeners.Below("gaap_http_domain", *instance.ListenerId), *instance.ListenerId, "HTTP", resource.ResourceName); err != nil {
			return err
		}
	}
	return nil
}

func (g *GaapGenerator) loadHTTPSListener(client *gaap.Client, listeners terraformutils.Selection, proxyID, resourceName string) error {
	request := gaap.NewDescribeHTTPSListenersRequest()
	request.ProxyId = &proxyID
	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.HTTPSListener, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeHTTPSListeners(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.ListenerSet...)
		if len(response.Response.ListenerSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.ListenerId,
			*instance.ListenerName+"_"+*instance.ListenerId,
			"tencentcloud_gaap_layer7_listener",
			"tencentcloud",
			map[string]string{"proxy_id": proxyID},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["proxy_id"] = "${tencentcloud_gaap_proxy." + resourceName + ".id}"
		g.Emit(listeners, resource)

		if !listeners.Visits(*instance.ListenerId) {
			continue
		}
		if err := g.loadDomain(client, listeners.Below("gaap_http_domain", *instance.ListenerId), *instance.ListenerId, "HTTPS", resource.ResourceName); err != nil {
			return err
		}
	}
	return nil
}

func (g *GaapGenerator) loadTCPListener(client *gaap.Client, listeners terraformutils.Selection, proxyID, resourceName string) error {
	request := gaap.NewDescribeTCPListenersRequest()
	request.ProxyId = &proxyID
	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.TCPListener, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeTCPListeners(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.ListenerSet...)
		if len(response.Response.ListenerSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.ListenerId,
			*instance.ListenerName+"_"+*instance.ListenerId,
			"tencentcloud_gaap_layer4_listener",
			"tencentcloud",
			map[string]string{"proxy_id": proxyID},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["proxy_id"] = "${tencentcloud_gaap_proxy." + resourceName + ".id}"
		g.Emit(listeners, resource)
	}
	return nil
}

func (g *GaapGenerator) loadUDPListener(client *gaap.Client, listeners terraformutils.Selection, proxyID, resourceName string) error {
	request := gaap.NewDescribeUDPListenersRequest()
	request.ProxyId = &proxyID
	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.UDPListener, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeUDPListeners(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.ListenerSet...)
		if len(response.Response.ListenerSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.ListenerId,
			*instance.ListenerName+"_"+*instance.ListenerId,
			"tencentcloud_gaap_layer4_listener",
			"tencentcloud",
			map[string]string{"proxy_id": proxyID},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["proxy_id"] = "${tencentcloud_gaap_proxy." + resourceName + ".id}"
		g.Emit(listeners, resource)
	}
	return nil
}

func (g *GaapGenerator) loadDomain(client *gaap.Client, domains terraformutils.Selection, listenerID, protocol, resourceName string) error {
	request := gaap.NewDescribeRulesRequest()
	request.ListenerId = &listenerID
	response, err := client.DescribeRules(request)
	if err != nil {
		return err
	}

	for _, domain := range response.Response.DomainRuleSet {
		resource := terraformutils.NewResource(
			fmt.Sprintf("%s+%s+%s", listenerID, protocol, *domain.Domain),
			fmt.Sprintf("%s+%s+%s", listenerID, protocol, *domain.Domain),
			"tencentcloud_gaap_http_domain",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["listener_id"] = "${tencentcloud_gaap_layer7_listener." + resourceName + ".id}"
		g.Emit(domains, resource)
		rules := domains.Below("gaap_http_rule", resource.InstanceState.ID)

		for _, rule := range domain.RuleSet {
			ruleResource := terraformutils.NewResource(
				*rule.RuleId,
				*rule.RuleId,
				"tencentcloud_gaap_http_rule",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			ruleResource.AdditionalFields["listener_id"] = "${tencentcloud_gaap_layer7_listener." + resourceName + ".id}"
			ruleResource.AdditionalFields["domain"] = "${tencentcloud_gaap_http_domain." + resource.ResourceName + ".domain}"
			g.Emit(rules, ruleResource)
		}
	}
	return nil
}

// TencentCloud 1.83.49 requires the content and replaces the certificate if it
// changes, but it neither reads the content nor imports a certificate.
const certificateReason = "the provider cannot read its content, so Terraform would replace the live certificate; manage it separately and refer to it by its ID"

// loadCertificate only reports the certificates.
func (g *GaapGenerator) loadCertificate(client *gaap.Client) error {
	request := gaap.NewDescribeCertificatesRequest()
	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*gaap.Certificate, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeCertificates(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.CertificateSet...)
		if len(response.Response.CertificateSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		if err := g.SkipResource(importreport.ReasonUnsupported, "tencentcloud_gaap_certificate", *instance.CertificateId, certificateReason); err != nil {
			return err
		}
	}

	return nil
}

func (g *GaapGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "tencentcloud_gaap_http_domain":
			delete(resource.Item, "client_certificate_id")
			delete(resource.Item, "realserver_certificate_id")
		case "tencentcloud_gaap_layer7_listener":
			delete(resource.Item, "client_certificate_id")
		}
	}

	return nil
}
