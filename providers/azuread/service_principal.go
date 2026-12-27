// SPDX-License-Identifier: Apache-2.0

package azuread

type ServicePrincipalServiceGenerator struct {
	AzureADService
}

func (az *ServicePrincipalServiceGenerator) InitResources() error {
	return az.initDirectoryObjects("service_principal")
}

func (az *ServicePrincipalServiceGenerator) PostConvertHook() error {
	az.omitFeatureBlocks()
	return nil
}

func (az *ServicePrincipalServiceGenerator) GetResourceConnections() map[string][]string {
	return map[string][]string{
		"servicePrincipal": {"id"},
	}
}
