// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	container "google.golang.org/api/container/v1beta1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

func TestGKEListDenialKeepsResponseOutOfLogs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"code":403,"message":"private-response"}}`, http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	client, err := container.NewService(t.Context(), option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	g := &GkeGenerator{}
	g.SetArgs(map[string]interface{}{"project": "demo"})
	var output bytes.Buffer
	old := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(old)
	err = g.listClusters(client)
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusForbidden {
		t.Fatalf("expected a classifiable denial, got %v", err)
	}
	if strings.Contains(output.String(), "private-response") {
		t.Error("GKE discovery logged the response before report redaction")
	}
}

func TestGKEClusterRetainsImporterProtection(t *testing.T) {
	g := &GkeGenerator{}
	g.SetArgs(map[string]interface{}{"project": "demo"})
	rows := g.initClusters(&container.ListClustersResponse{Clusters: []*container.Cluster{{
		Name: "demo-cluster", Location: "us-central1", NodePools: []*container.NodePool{{Name: "workers"}},
	}}})
	if len(rows) != 2 || rows[0].InstanceState.Attributes["deletion_protection"] != "true" {
		t.Fatalf("direct cluster refresh must preserve the upstream importer's deletion protection: %v", rows)
	}
	if _, exists := rows[1].InstanceState.Attributes["deletion_protection"]; exists {
		t.Error("cluster protection leaked into node pool state")
	}
}
