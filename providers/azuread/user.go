// SPDX-License-Identifier: Apache-2.0

package azuread

type UserServiceGenerator struct {
	AzureADService
}

func (az *UserServiceGenerator) InitResources() error {
	return az.initDirectoryObjects("user")
}

func (az *UserServiceGenerator) GetResourceConnections() map[string][]string {
	return map[string][]string{
		"user": {"id"},
	}
}
