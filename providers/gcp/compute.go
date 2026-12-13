// SPDX-License-Identifier: Apache-2.0

// AUTO-GENERATED CODE. DO NOT EDIT.
package gcp

import (
	"github.com/chenrui333/terraformer/terraformutils"
)

func computeServiceFactories() map[string]func() terraformutils.ServiceGenerator {
	return map[string]func() terraformutils.ServiceGenerator{
		"addresses":                   func() terraformutils.ServiceGenerator { return &AddressesGenerator{} },
		"autoscalers":                 func() terraformutils.ServiceGenerator { return &AutoscalersGenerator{} },
		"backendBuckets":              func() terraformutils.ServiceGenerator { return &BackendBucketsGenerator{} },
		"backendServices":             func() terraformutils.ServiceGenerator { return &BackendServicesGenerator{} },
		"disks":                       func() terraformutils.ServiceGenerator { return &DisksGenerator{} },
		"externalVpnGateways":         func() terraformutils.ServiceGenerator { return &ExternalVpnGatewaysGenerator{} },
		"firewall":                    func() terraformutils.ServiceGenerator { return &FirewallGenerator{} },
		"forwardingRules":             func() terraformutils.ServiceGenerator { return &ForwardingRulesGenerator{} },
		"globalAddresses":             func() terraformutils.ServiceGenerator { return &GlobalAddressesGenerator{} },
		"globalForwardingRules":       func() terraformutils.ServiceGenerator { return &GlobalForwardingRulesGenerator{} },
		"healthChecks":                func() terraformutils.ServiceGenerator { return &HealthChecksGenerator{} },
		"httpHealthChecks":            func() terraformutils.ServiceGenerator { return &HttpHealthChecksGenerator{} },
		"httpsHealthChecks":           func() terraformutils.ServiceGenerator { return &HttpsHealthChecksGenerator{} },
		"images":                      func() terraformutils.ServiceGenerator { return &ImagesGenerator{} },
		"instanceGroupManagers":       func() terraformutils.ServiceGenerator { return &InstanceGroupManagersGenerator{} },
		"instanceGroups":              func() terraformutils.ServiceGenerator { return &InstanceGroupsGenerator{} },
		"instanceTemplates":           func() terraformutils.ServiceGenerator { return &InstanceTemplatesGenerator{} },
		"interconnectAttachments":     func() terraformutils.ServiceGenerator { return &InterconnectAttachmentsGenerator{} },
		"networkEndpointGroups":       func() terraformutils.ServiceGenerator { return &NetworkEndpointGroupsGenerator{} },
		"networks":                    func() terraformutils.ServiceGenerator { return &NetworksGenerator{} },
		"nodeGroups":                  func() terraformutils.ServiceGenerator { return &NodeGroupsGenerator{} },
		"nodeTemplates":               func() terraformutils.ServiceGenerator { return &NodeTemplatesGenerator{} },
		"packetMirrorings":            func() terraformutils.ServiceGenerator { return &PacketMirroringsGenerator{} },
		"regionAutoscalers":           func() terraformutils.ServiceGenerator { return &RegionAutoscalersGenerator{} },
		"regionBackendServices":       func() terraformutils.ServiceGenerator { return &RegionBackendServicesGenerator{} },
		"regionDisks":                 func() terraformutils.ServiceGenerator { return &RegionDisksGenerator{} },
		"regionHealthChecks":          func() terraformutils.ServiceGenerator { return &RegionHealthChecksGenerator{} },
		"regionInstanceGroupManagers": func() terraformutils.ServiceGenerator { return &RegionInstanceGroupManagersGenerator{} },
		"regionInstanceGroups":        func() terraformutils.ServiceGenerator { return &RegionInstanceGroupsGenerator{} },
		"regionSslCertificates":       func() terraformutils.ServiceGenerator { return &RegionSslCertificatesGenerator{} },
		"regionTargetHttpProxies":     func() terraformutils.ServiceGenerator { return &RegionTargetHttpProxiesGenerator{} },
		"regionTargetHttpsProxies":    func() terraformutils.ServiceGenerator { return &RegionTargetHttpsProxiesGenerator{} },
		"regionUrlMaps":               func() terraformutils.ServiceGenerator { return &RegionUrlMapsGenerator{} },
		"reservations":                func() terraformutils.ServiceGenerator { return &ReservationsGenerator{} },
		"resourcePolicies":            func() terraformutils.ServiceGenerator { return &ResourcePoliciesGenerator{} },
		"routers":                     func() terraformutils.ServiceGenerator { return &RoutersGenerator{} },
		"routes":                      func() terraformutils.ServiceGenerator { return &RoutesGenerator{} },
		"securityPolicies":            func() terraformutils.ServiceGenerator { return &SecurityPoliciesGenerator{} },
		"sslCertificates":             func() terraformutils.ServiceGenerator { return &SslCertificatesGenerator{} },
		"sslPolicies":                 func() terraformutils.ServiceGenerator { return &SslPoliciesGenerator{} },
		"subnetworks":                 func() terraformutils.ServiceGenerator { return &SubnetworksGenerator{} },
		"targetHttpProxies":           func() terraformutils.ServiceGenerator { return &TargetHttpProxiesGenerator{} },
		"targetHttpsProxies":          func() terraformutils.ServiceGenerator { return &TargetHttpsProxiesGenerator{} },
		"targetInstances":             func() terraformutils.ServiceGenerator { return &TargetInstancesGenerator{} },
		"targetPools":                 func() terraformutils.ServiceGenerator { return &TargetPoolsGenerator{} },
		"targetSslProxies":            func() terraformutils.ServiceGenerator { return &TargetSslProxiesGenerator{} },
		"targetTcpProxies":            func() terraformutils.ServiceGenerator { return &TargetTcpProxiesGenerator{} },
		"targetVpnGateways":           func() terraformutils.ServiceGenerator { return &TargetVpnGatewaysGenerator{} },
		"urlMaps":                     func() terraformutils.ServiceGenerator { return &UrlMapsGenerator{} },
		"vpnTunnels":                  func() terraformutils.ServiceGenerator { return &VpnTunnelsGenerator{} },
	}
}
