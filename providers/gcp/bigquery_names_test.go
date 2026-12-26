// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/bigquery/v2"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func discoverBigQuery(t *testing.T, datasets string) (*BigQueryGenerator, error) {
	t.Helper()
	const root = "/projects/demo/datasets"
	client, err := bigquery.NewService(t.Context(), jsonServer(t, map[string]string{
		root:               datasets,
		root + "/a/tables": `{"tables":[{"id":"demo:a.orders","friendlyName":"Orders"},{"id":"demo:a.users"}]}`,
		root + "/b/tables": `{"tables":[{"id":"demo:b.orders","friendlyName":"Orders"}]}`,
		root + "/c/tables": `{}`,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	g := &BigQueryGenerator{}
	g.SetProviderName("google")
	globalArgs(g, "")
	g.Resources, err = g.createDatasets(t.Context(), client.Datasets.List("demo"), client)
	return g, err
}

// A friendly name is decorative and need not be unique.
func TestBigQueryFriendlyNames(t *testing.T) {
	g, err := discoverBigQuery(t, `{"datasets":[{"id":"demo:a","friendlyName":"Sales"},{"id":"demo:b","friendlyName":"Sales"},{"id":"demo:c","friendlyName":"Finance"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	var got []string
	for _, r := range g.Resources {
		got = append(got, r.InstanceInfo.Id)
	}
	want := []string{
		"google_bigquery_dataset." + terraformutils.TfSanitize("demo:a"),
		"google_bigquery_table." + terraformutils.TfSanitize("demo:a.orders"),
		"google_bigquery_table." + terraformutils.TfSanitize("demo:a.users"),
		"google_bigquery_dataset." + terraformutils.TfSanitize("demo:b"),
		"google_bigquery_table." + terraformutils.TfSanitize("demo:b.orders"),
		"google_bigquery_dataset." + terraformutils.TfSanitize("Finance"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("want %v, got %v", want, got)
	}
}

func TestBigQueryIncompleteDatasets(t *testing.T) {
	if g, err := discoverBigQuery(t, `{"datasets":[{"id":"demo:c"}],"unreachable":["europe-west5"]}`); err == nil ||
		!strings.Contains(importreport.ProviderFailure("discovery", err).Error(), "retry the import") {
		t.Errorf("partial inventory succeeded with %v: %v", g.ids(), err)
	}
	if g, err := discoverBigQuery(t, `{"datasets":[{"id":"demo:c"}],"nextPageToken":"again"}`); err == nil || !strings.Contains(err.Error(), "repeated page token") {
		t.Errorf("repeated token returned %v: %v", g.ids(), err)
	}
	if g, err := discoverBigQuery(t, `{}`); err != nil || len(g.Resources) != 0 {
		t.Errorf("empty inventory returned %v: %v", g.ids(), err)
	}
}
