// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"strconv"
	"strings"
)

// Google copies only label keys already in state during a read. Seed them so
// labels reach the configuration. terraform_labels also carries the provider's
// own attribution label; leaving that out plans a change on each import.
func seedLabels(attributes, labels map[string]string) map[string]string {
	owned := 0
	for key, value := range labels {
		if !strings.HasPrefix(key, "goog-") {
			attributes["labels."+key] = value
			owned++
		} else if key != attributionLabel {
			continue
		}
		attributes["terraform_labels."+key] = value
	}
	if owned != 0 {
		attributes["labels.%"] = strconv.Itoa(owned)
	}
	if labels[attributionLabel] != "" {
		owned++
	}
	if owned != 0 {
		attributes["terraform_labels.%"] = strconv.Itoa(owned)
	}
	return attributes
}

const attributionLabel = "goog-terraform-provisioned"

// The goog- prefix is reserved, so only a Google service can set this owner.
func managedByGoogle(labels map[string]string) bool {
	return labels["goog-managed-by"] != ""
}

// A label can have an empty value, which conversion otherwise drops.
var labelValues = []string{"labels."}
