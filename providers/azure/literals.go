// SPDX-License-Identifier: Apache-2.0

package azure

import "github.com/chenrui333/terraformer/terraformutils"

// PostRefreshCleanup runs once for every service, before any PostConvertHook
// adds an expression. Azure text can contain ${...}, which HCL would evaluate.
func (az *AzureService) PostRefreshCleanup() {
	az.Service.PostRefreshCleanup()
	terraformutils.EscapeResourceLiterals(az.Resources)
}
