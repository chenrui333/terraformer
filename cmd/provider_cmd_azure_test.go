//go:build !tfm_select || tfm_azure

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"slices"
	"testing"
)

func TestAzureStorageSelection(t *testing.T) {
	for _, tc := range []struct {
		resources, excludes []string
		wantBlobs           bool
	}{
		{[]string{"*"}, nil, false},
		{[]string{"*"}, []string{"disk"}, false},
		{[]string{"*", "storage_blob"}, nil, true},
		{[]string{"storage_blob", "*"}, []string{"disk"}, true},
		{[]string{"*", "storage_blob"}, []string{"storage_blob"}, false},
		{[]string{"storage_container", "storage_blob"}, nil, true},
	} {
		opts := azureImportOptions(ImportOptions{Resources: tc.resources, Excludes: tc.excludes})
		selected, err := filterValidationResources(newAzureProvider(), opts.Resources, opts.Excludes)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(selected, "storage_blob") != tc.wantBlobs || !slices.Contains(selected, "storage_container") {
			t.Errorf("selection for %v excluding %v: got %v", tc.resources, tc.excludes, selected)
		}
	}
}
