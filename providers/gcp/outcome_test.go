// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// The facade embeds a second service. Skips must not end there.
func TestIneligibleObjectsReachTheReport(t *testing.T) {
	wrapped := &CloudSQLGenerator{}
	skips := &importreport.Skips{}
	(&GCPFacade{service: wrapped}).CollectSkips(skips)
	if err := wrapped.ineligible(importreport.ReasonProviderManaged, sqlDatabase, "one:mysql", "it is an engine system database", false); err != nil {
		t.Fatal(err)
	}
	if err := wrapped.ineligibleList(importreport.ReasonNotReady, sqlDatabase, "one", "the instance is stopped", false); err != nil {
		t.Fatal(err)
	}
	err := wrapped.ineligible(importreport.ReasonUnsupported, sqlInstance, "one", "it represents an external server", true)
	if importreport.ReasonFor(err, "") != importreport.ReasonUnsupported {
		t.Errorf("selected object: %v", err)
	}
	want := []importreport.Skip{
		{Reason: importreport.ReasonNotReady, Type: "google_sql_database", Lists: 1},
		{Reason: importreport.ReasonProviderManaged, Type: "google_sql_database", Objects: 1},
	}
	if got := skips.All(); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
