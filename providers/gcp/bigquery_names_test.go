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

func discoverBigQuery(t *testing.T, datasets string, filters ...string) (*BigQueryGenerator, error) {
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
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	g.Resources, err = g.createDatasets(t.Context(), client.Datasets.List("demo"), client)
	return g, err
}

// A friendly name is decorative and need not be unique.
func TestBigQueryFriendlyNames(t *testing.T) {
	const datasets = `{"datasets":[{"id":"demo:a","friendlyName":"Sales"},{"id":"demo:b","friendlyName":"Sales"},{"id":"demo:c","friendlyName":"Finance"}]}`
	for _, tt := range []struct {
		filters []string
		want    []string
	}{
		{nil, []string{"dataset demo:a", "table demo:a.orders", "table demo:a.users", "dataset demo:b", "table demo:b.orders", "dataset Finance"}},
		{[]string{"bigquery_table='demo:a.orders'", "bigquery_dataset='demo:b'"}, []string{"table Orders", "dataset Sales"}},
		{[]string{"Name=dataset_id;Value=a"}, []string{"dataset Sales", "table Orders", "table demo:a.users"}},
	} {
		g, err := discoverBigQuery(t, datasets, tt.filters...)
		if err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		for i := range g.Resources {
			// Google replaces the ID of a table during refresh.
			if state := g.Resources[i].InstanceState; state.Attributes["table_id"] != "" {
				state.ID = "projects/demo/datasets/" + state.Attributes["dataset_id"] + "/tables/" + state.Attributes["table_id"]
			}
		}
		g.PostRefreshCleanup()
		var got, want []string
		for _, r := range g.Resources {
			got = append(got, r.InstanceInfo.Id)
		}
		for _, name := range tt.want {
			kind, name, _ := strings.Cut(name, " ")
			want = append(want, "google_bigquery_"+kind+"."+terraformutils.TfSanitize(name))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%v: want %v, got %v", tt.filters, want, got)
		}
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
