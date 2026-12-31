// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	// The digest covers the permission type and principal, not the opaque
	// permission ID that the provider records.
	register("aws_vpc_endpoint_service_allowed_principal", "vpc_endpoint_service", `^vpce-svc-(?:[0-9a-f]{8}|[0-9a-f]{17})/[0-9a-f]{64}$`, "principal_type permission_type principal_account", 0)
	member := `^arn:aws(?:-[a-z0-9-]+)?:ram:[a-z0-9-]+:[0-9]{12}:resource-share/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/[0-9a-f]{64}$`
	register("aws_ram_principal_association", "ram", member, "state principal_type principal_account", 0)
	register("aws_ram_resource_association", "ram", member, "state resource_service", 0)
	register("aws_ec2_transit_gateway_peering_attachment", "transit_gateway", `^tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state", importByID)
}
