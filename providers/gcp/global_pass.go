// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"log"
	"slices"

	"google.golang.org/api/compute/v1"
)

// These services list one region or its zones. The global pass, the default of
// --regions, has neither: it would find no zones, or ask for a region without
// a name.
var regionalServices = map[string][]string{
	"addresses":                   {"compute_address"},
	"autoscalers":                 {"compute_autoscaler"},
	"cloudFunctions":              {"cloudfunctions_function", "cloudfunctions2_function"},
	"cloudRun":                    {cloudRunService},
	"cloudtasks":                  {"cloud_tasks_queue"},
	"dataProc":                    {"dataproc_cluster"},
	"disks":                       {"compute_disk"},
	"forwardingRules":             {"compute_forwarding_rule"},
	"instanceGroupManagers":       {"compute_instance_group_manager"},
	"instanceGroups":              {"compute_instance_group"},
	"instances":                   {computeInstance},
	"interconnectAttachments":     {"compute_interconnect_attachment"},
	"memoryStore":                 {"redis_instance"},
	"networkEndpointGroups":       {"compute_network_endpoint_group"},
	"nodeGroups":                  {"compute_node_group"},
	"nodeTemplates":               {"compute_node_template"},
	"packetMirrorings":            {"compute_packet_mirroring"},
	"regionAutoscalers":           {"compute_region_autoscaler"},
	"regionBackendServices":       {"compute_region_backend_service"},
	"regionDisks":                 {"compute_region_disk"},
	"regionHealthChecks":          {"compute_region_health_check"},
	"regionInstanceGroupManagers": {"compute_region_instance_group_manager"},
	"regionSslCertificates":       {regionSslCertificate},
	"regionTargetHttpProxies":     {"compute_region_target_http_proxy"},
	"regionTargetHttpsProxies":    {"compute_region_target_https_proxy"},
	"regionUrlMaps":               {"compute_region_url_map"},
	"reservations":                {"compute_reservation"},
	"resourcePolicies":            {"compute_resource_policy"},
	"routers":                     {computeRouter, routerNat},
	"schedulerJobs":               {"cloud_scheduler_job"},
	"subnetworks":                 {"compute_subnetwork"},
	"targetInstances":             {"compute_target_instance"},
	"targetPools":                 {"compute_target_pool"},
	"targetVpnGateways":           {"compute_vpn_gateway"},
	"vpnTunnels":                  {"compute_vpn_tunnel"},
}

// skipGlobalPass reports whether the service has nothing to list in this pass.
// Unless the command also selects a region, its objects stay unread.
func (s *GCPFacade) skipGlobalPass() bool {
	types := regionalServices[s.service.GetName()]
	region, _ := s.service.GetArgs()["region"].(compute.Region)
	if len(types) == 0 || region.Name != "" || len(region.Zones) != 0 {
		return false
	}
	regions, _ := s.service.GetArgs()["regions"].([]string)
	if slices.ContainsFunc(regions, computeRegion.MatchString) {
		return true
	}
	log.Printf("%s: not read, because it belongs to a region; add one to --regions", s.service.GetName())
	if routers, ok := s.service.(*RoutersGenerator); ok {
		types = routers.kinds() // The other services import all their types.
	}
	if counter, ok := s.service.(interface{ CountUnselected(resourceType string) }); ok {
		for _, kind := range types {
			counter.CountUnselected("google_" + kind)
		}
	}
	return true
}
