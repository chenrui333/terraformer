// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils/internal/provideraddr"
)

func ProviderSource(providerName string) string {
	return provideraddr.Source(providerName)
}

func ProviderConfigAddress(providerName string) string {
	return fmt.Sprintf("provider[\"registry.terraform.io/%s\"]", ProviderSource(providerName))
}
