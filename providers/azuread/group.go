// SPDX-License-Identifier: Apache-2.0

package azuread

type GroupServiceGenerator struct {
	AzureADService
}

func (az *GroupServiceGenerator) InitResources() error {
	return az.initDirectoryObjects("group")
}

func (az *GroupServiceGenerator) GetResourceConnections() map[string][]string {
	return map[string][]string{
		"group": {"id"},
	}
}
