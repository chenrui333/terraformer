// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"testing"
)

func TestServiceManagedNetworkInterfaces(t *testing.T) {
	const interfaces = `<DescribeNetworkInterfacesResponse><networkInterfaceSet>
		<item><networkInterfaceId>eni-nat</networkInterfaceId><requesterManaged>true</requesterManaged></item>
		<item><networkInterfaceId>eni-operator</networkInterfaceId><requesterManaged>false</requesterManaged><operator><managed>true</managed><principal>eks.amazonaws.com</principal></operator></item>
		<item><networkInterfaceId>eni-user</networkInterfaceId><requesterManaged>false</requesterManaged><operator><managed>false</managed></operator></item>
		<item><networkInterfaceId>eni-old</networkInterfaceId></item>
	</networkInterfaceSet></DescribeNetworkInterfacesResponse>`
	for _, id := range []string{"eni-nat", "eni-operator"} {
		checkDiscoverySkip(t, "network_interface", id, func(t *testing.T, filter string) error {
			g := EniGenerator{AWSService: discoveryService(func(*http.Request) (*http.Response, error) {
				return discoveryXML(200, interfaces)
			})}
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
			err := g.InitResources()
			if err == nil {
				assertResourceIDs(t, g.Resources, "aws_network_interface eni-user", "aws_network_interface eni-old")
			}
			return err
		})
	}
}
