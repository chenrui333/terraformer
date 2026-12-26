// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	// The digest covers the permission type and principal, not the opaque
	// permission ID that the provider records.
	Register("aws_vpc_endpoint_service_allowed_principal", Capability{Service: "vpc_endpoint_service", Fields: []string{"principal_type", "permission_type", "principal_account"}, StateID: lazyregexp.New(`^vpce-svc-(?:[0-9a-f]{8}|[0-9a-f]{17})/[0-9a-f]{64}$`)})
	member := lazyregexp.New(`^arn:aws(?:-[a-z0-9-]+)?:ram:[a-z0-9-]+:[0-9]{12}:resource-share/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/[0-9a-f]{64}$`)
	Register("aws_ram_principal_association", Capability{Service: "ram", Fields: []string{"state", "principal_type", "principal_account"}, StateID: member})
	Register("aws_ram_resource_association", Capability{Service: "ram", Fields: []string{"state", "resource_service"}, StateID: member})
	Register("aws_ec2_transit_gateway_peering_attachment", Capability{Service: "transit_gateway", Fields: []string{"state"}, StateID: lazyregexp.New(`^tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
}
