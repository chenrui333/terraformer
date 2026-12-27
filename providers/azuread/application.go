// SPDX-License-Identifier: Apache-2.0

package azuread

type ApplicationServiceGenerator struct {
	AzureADService
}

func (az *ApplicationServiceGenerator) InitResources() error {
	return az.initDirectoryObjects("application")
}

func (az *ApplicationServiceGenerator) PostConvertHook() error {
	az.omitFeatureBlocks()
	return nil
}

func (az *ApplicationServiceGenerator) GetResourceConnections() map[string][]string {
	return map[string][]string{
		"application": {"id"},
	}
}
