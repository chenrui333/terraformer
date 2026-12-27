// SPDX-License-Identifier: Apache-2.0

package honeycombio

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/zclconf/go-cty/cty"
)

func TestBoardImportProviderFloor(t *testing.T) {
	t.Chdir(t.TempDir())
	var provider HoneycombProvider
	for _, version := range []string{"0.10.0", "0.43.0", "0.44.0-rc1", "0.44.0", "0.58.0"} {
		dir := t.TempDir()
		t.Setenv("TF_DATA_DIR", dir)
		plugin := filepath.Join(dir, "providers", "registry.terraform.io", "honeycombio", "honeycombio", version, runtime.GOOS+"_"+runtime.GOARCH)
		if err := os.MkdirAll(plugin, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(plugin, "terraform-provider-honeycombio_v"+version), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		err := provider.ValidateImport([]string{"trigger", "board"})
		if supported := version == "0.44.0" || version == "0.58.0"; supported != (err == nil) {
			t.Errorf("board validation for %s: got %v, want supported=%t", version, err, supported)
		}
		if err := provider.ValidateImport([]string{"trigger"}); err != nil {
			t.Fatalf("board requirements applied to trigger: %v", err)
		}
	}
}

func TestFlexibleBoardDiscovery(t *testing.T) {
	t.Setenv("HONEYCOMBIO_DEBUG", "false")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/datasets/api-logs":
			_, _ = fmt.Fprint(w, `{"slug":"api-logs","name":"API Logs"}`)
		case "/1/boards":
			_, _ = fmt.Fprint(w, `[
				{"type":"flexible","id":"B1","name":"Mixed","panels":[
					{"type":"query","query_panel":{"dataset":"API Logs","query_id":"Q","query_annotation_id":"A"}},
					{"type":"slo","slo_panel":{"slo_id":"S"}},
					{"type":"text","text_panel":{"content":""}}]},
				{"type":"flexible","id":"B2","name":"Env","panels":[{"type":"query","query_panel":{"query_id":"Q2","query_annotation_id":"A2"}}]},
				{"type":"classic","id":"B3","name":"Classic"},
				{"type":"flexible","id":"B4","name":"Other","panels":[{"type":"query","query_panel":{"dataset":"Other","query_id":"Q3","query_annotation_id":"A3"}}]},
				{"type":"flexible","id":"B5","name":"Incomplete","panels":[{"type":"query","query_panel":{"dataset":"API Logs","query_id":"Q"}}]},
				{"type":"flexible","id":"B6","name":"Unknown","panels":[{"type":"other"}]}
			]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		datasets []string
		filter   string
		want     string
	}{
		{[]string{"api-logs"}, "", "B1"},
		{[]string{"api-logs", "__all__"}, "board=B2", "B2"},
		{[]string{"api-logs", "__all__"}, "flexible_board=B1", "B1"},
	} {
		g := &BoardGenerator{}
		g.SetArgs(map[string]interface{}{"api_key": "test", "api_url": server.URL, "datasets": tc.datasets})
		if tc.filter != "" {
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
		}
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		if len(g.Resources) != 1 || g.Resources[0].InstanceInfo.Type != "honeycombio_flexible_board" || g.Resources[0].InstanceState.ID != tc.want {
			t.Fatalf("%+v: unexpected board seeds: %+v", tc, g.Resources)
		}
		if tc.want == "B1" {
			checkBoardText(t, g)
		}
	}
}

// Datasets can share a name, and a board can refer to one by name or slug.
func TestBoardQueriesFindDataset(t *testing.T) {
	t.Setenv("HONEYCOMBIO_DEBUG", "false")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/datasets":
			_, _ = fmt.Fprint(w, `[{"slug":"api-logs","name":"API Logs"},{"slug":"api-logs-2","name":"API Logs"}]`)
		case "/1/boards":
			_, _ = fmt.Fprint(w, `[{"type":"flexible","id":"B1","name":"Name","panels":[{"type":"query","query_panel":{"dataset":"API Logs","query_id":"Q1","query_annotation_id":"A1"}}]},
				{"type":"flexible","id":"B2","name":"Slug","panels":[{"type":"query","query_panel":{"dataset":"api-logs-2","query_id":"Q2","query_annotation_id":"A2"}}]},
				{"type":"classic","id":"B3","name":"Classic"}]`)
		default:
			_, _ = fmt.Fprint(w, `[]`)
		}
	}))
	defer server.Close()
	boards, queries, annotations, datasets := &BoardGenerator{}, &QueryGenerator{}, &QueryAnnotationGenerator{}, &DatasetGenerator{}
	for want, g := range map[string]terraformutils.ServiceGenerator{"[B1 B2]": boards, "[Q1 Q2]": queries, "[A1 A2]": annotations, "[api-logs api-logs-2]": datasets} {
		g.SetProviderName("honeycombio")
		g.SetArgs(map[string]interface{}{"api_key": "test", "api_url": server.URL, "datasets": []string{}})
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range g.GetResources() {
			ids = append(ids, r.InstanceState.ID)
		}
		slices.Sort(ids)
		if got := fmt.Sprint(ids); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if err := boards.ParseFilters([]string{"board=B3"}); err != nil {
		t.Fatal(err)
	}
	if err := boards.InitResources(); err == nil || !strings.Contains(err.Error(), "B3") {
		t.Errorf("selected classic board: got %v, want an error", err)
	}
}

// --datasets leaves boards out by request, unless a filter names one of them.
func TestBoardsOutsideSelectedDatasets(t *testing.T) {
	t.Setenv("HONEYCOMBIO_DEBUG", "false")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/datasets/api":
			_, _ = fmt.Fprint(w, `{"slug":"api","name":"API"}`)
		case "/1/datasets":
			_, _ = fmt.Fprint(w, `[{"slug":"api","name":"API"}]`)
		default:
			_, _ = fmt.Fprint(w, `[{"type":"flexible","id":"B1","name":"API","panels":[{"type":"query","query_panel":{"dataset":"api","query_id":"Q","query_annotation_id":"A"}}]},
				{"type":"flexible","id":"B2","name":"Web","panels":[{"type":"query","query_panel":{"dataset":"web","query_id":"Q","query_annotation_id":"A"}}]},
				{"type":"flexible","id":"B3","name":"Both","panels":[{"type":"query","query_panel":{"dataset":"web","query_id":"Q","query_annotation_id":"A"}},{"type":"other"}]}]`)
		}
	}))
	defer server.Close()
	unsupported := func(n int) []importreport.Skip {
		return []importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: "honeycombio_flexible_board", Objects: n}}
	}
	for _, tc := range []struct {
		datasets []string
		filter   string
		skips    []importreport.Skip
		fails    bool
	}{
		{[]string{"api"}, "", unsupported(1), false}, // B3 has an unknown panel as well
		{nil, "", unsupported(2), false},             // B2 uses a dataset that does not exist
		{[]string{"api"}, "board=B1", nil, false},
		{[]string{"api"}, "board=B2", nil, true},
	} {
		g, skips := &BoardGenerator{}, &importreport.Skips{}
		g.SetProviderName("honeycombio")
		g.CollectSkips(skips)
		g.SetArgs(map[string]interface{}{"api_key": "test", "api_url": server.URL, "datasets": tc.datasets})
		if tc.filter != "" {
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
		}
		if err := g.InitResources(); (err != nil) != tc.fails || !slices.Equal(skips.All(), tc.skips) {
			t.Errorf("--datasets=%v --filter=%s: got skips %v and %v, want %v and failure %t", tc.datasets, tc.filter, skips.All(), err, tc.skips, tc.fails)
		}
	}
}

func checkBoardText(t *testing.T, g *BoardGenerator) {
	t.Helper()
	r := &g.Resources[0]
	r.InstanceState.Attributes = map[string]string{
		"panel.#": "2", "panel.0.text_panel.#": "1", "panel.0.text_panel.0.content": "",
		"panel.1.text_panel.#": "1", "panel.1.text_panel.0.content": "${example} %{example}",
	}
	var allow []*regexp.Regexp
	for _, rule := range r.AllowEmptyValues {
		allow = append(allow, regexp.MustCompile(rule))
	}
	parser := terraformutils.NewFlatmapParser(r.InstanceState.Attributes, nil, allow)
	if err := r.ParseTFstate(parser, cty.Object(map[string]cty.Type{
		"panel": cty.List(cty.Object(map[string]cty.Type{
			"text_panel": cty.List(cty.Object(map[string]cty.Type{"content": cty.String})),
		})),
	})); err != nil {
		t.Fatal(err)
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	hcl, err := terraformutils.HclPrintResource(g.Resources, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hcl), `content = ""`) || !strings.Contains(string(hcl), `content = "$${example} %%{example}"`) || r.InstanceState.Attributes["panel.1.text_panel.0.content"] != "${example} %{example}" {
		t.Fatalf("expected empty and literal text without changing state:\n%s", hcl)
	}
}

func TestFlexibleBoardConnections(t *testing.T) {
	board := terraformutils.NewSimpleResource("B", "B", "honeycombio_flexible_board", "honeycombio", nil)
	query := map[string]interface{}{"query_id": "Q", "query_annotation_id": "A"}
	slo := map[string]interface{}{"slo_id": "S"}
	board.Item = map[string]interface{}{"panel": []interface{}{
		map[string]interface{}{"query_panel": []interface{}{query}},
		map[string]interface{}{"slo_panel": []interface{}{slo}},
	}}
	resources := map[string][]terraformutils.Resource{"board": {board}}
	for service, id := range map[string]string{"query": "Q", "query_annotation": "A", "slo": "S"} {
		resources[service] = []terraformutils.Resource{terraformutils.NewResource(id, id, "honeycombio_"+service, "honeycombio", map[string]string{"id": id}, nil, nil)}
	}
	// The Boards API exposes the dataset for filtering, but the flexible
	// panel schema only links to it through the saved query.
	resources["query"][0].Item = map[string]interface{}{"dataset": "API Logs"}
	resources["dataset"] = []terraformutils.Resource{
		terraformutils.NewResource("api-logs", "api-logs", "honeycombio_dataset", "honeycombio", map[string]string{"name": "API Logs"}, nil, nil),
	}
	terraformutils.ConnectServices(resources, true, (HoneycombProvider{}).GetResourceConnections())
	if got := resources["query"][0].Item["dataset"]; got != "${data.terraform_remote_state.dataset.outputs.honeycombio_dataset_tfer--api-logs_name}" {
		t.Errorf("incorrect dataset reference on the board's saved query: %v", got)
	}
	for service, field := range map[string]interface{}{"query": query["query_id"], "query_annotation": query["query_annotation_id"], "slo": slo["slo_id"]} {
		if field != "${data.terraform_remote_state."+service+".outputs.honeycombio_"+service+"_"+resources[service][0].ResourceName+"_id}" {
			t.Errorf("incorrect %s panel reference: %v", service, field)
		}
	}
}
