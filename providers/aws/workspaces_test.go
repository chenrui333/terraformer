// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cbor "github.com/chenrui333/terraformer/internal/cbortest"
	"github.com/chenrui333/terraformer/terraformutils"
)

// discoveryCBOR encodes a JSON object of strings, lists and objects.
func discoveryCBOR(t *testing.T, text string) (*http.Response, error) {
	t.Helper()
	var convert func(any) cbor.Value
	convert = func(value any) cbor.Value {
		switch v := value.(type) {
		case string:
			return cbor.String(v)
		case []any:
			list := cbor.List{}
			for _, item := range v {
				list = append(list, convert(item))
			}
			return list
		case map[string]any:
			object := cbor.Map{}
			for key, item := range v {
				object[key] = convert(item)
			}
			return object
		}
		t.Fatalf("unsupported value %v", value)
		return nil
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(text), &body); err != nil {
		t.Fatal(err)
	}
	return routingCBOR(convert(body).(cbor.Map))
}

// The provider rejects these computed arguments for a pool directory.
func TestWorkspacesPoolDirectoryArguments(t *testing.T) {
	g := WorkspacesGenerator{}
	for _, kind := range []string{"POOLS", "PERSONAL"} {
		r := terraformutils.NewSimpleResource(kind, kind, "aws_workspaces_directory", "aws", nil)
		r.Item = map[string]any{"directory_id": kind, "self_service_permissions": []any{}, "workspace_type": kind}
		g.Resources = append(g.Resources, r)
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources[0].Item) != 1 || len(g.Resources[1].Item) != 3 {
		t.Fatalf("pool = %v, personal = %v", g.Resources[0].Item, g.Resources[1].Item)
	}
}

// Pool directories, and personal ones until their first WorkSpace, are absent
// from the list of WorkSpaces.
func TestWorkspacesDirectoriesWithoutWorkspaces(t *testing.T) {
	discover := func(t *testing.T, filter string) (*WorkspacesGenerator, error) {
		g := &WorkspacesGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			_, operation, _ := strings.Cut(r.URL.Path, "/operation/")
			switch operation {
			case "DescribeWorkspaces":
				return discoveryCBOR(t, `{"Workspaces":[{"WorkspaceId":"ws-1","DirectoryId":"d-used"},{"WorkspaceId":"ws-2","DirectoryId":"d-used"}]}`)
			case "DescribeWorkspaceDirectories":
				return discoveryCBOR(t, `{"Directories":[{"DirectoryId":"d-used","State":"REGISTERED"},{"DirectoryId":"d-empty","State":"REGISTERED"},
					{"DirectoryId":"wsd-pool","State":"REGISTERED","WorkspaceType":"POOLS"},{"DirectoryId":"d-gone","State":"DEREGISTERED"}]}`)
			}
			return discoveryCBOR(t, "{}")
		})}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		return g, g.InitResources()
	}
	checkDiscoverySkip(t, "workspaces_directory", "d-gone", func(t *testing.T, filter string) error {
		g, err := discover(t, filter)
		if err == nil {
			assertResourceIDs(t, g.Resources, "aws_workspaces_directory d-used", "aws_workspaces_directory d-empty", "aws_workspaces_directory wsd-pool",
				"aws_workspaces_workspace ws-1", "aws_workspaces_workspace ws-2")
		}
		return err
	})
}
