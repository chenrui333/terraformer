// SPDX-License-Identifier: Apache-2.0

package gcp

// PostConvertHook leaves out VLAN 0, which Google reads for an untagged NIC.
func (g *InstanceTemplatesGenerator) PostConvertHook() error {
	g.OmitZero("google_compute_instance_template", "network_interface.vlan")
	return nil
}
