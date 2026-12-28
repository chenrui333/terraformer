// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"net/http"
	"testing"

	"github.com/IBM-Cloud/bluemix-go/models"
	kp "github.com/IBM/keyprotect-go-client"
)

// Resource Controller lists the Key Protect instances of all regions, but each
// regional endpoint knows only its own.
func TestKeyProtectReadsOnlyItsRegion(t *testing.T) {
	server := newPageServer(t, map[string]http.HandlerFunc{
		"/api/v2/keys": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Bluemix-Instance") != "here" {
				http.Error(w, `{"resources":[{"errorMsg":"Not Found: instance does not exist"}]}`, http.StatusNotFound)
				return
			}
			jsonResponse(`{"metadata":{"collectionTotal":1},"resources":[{"id":"key","name":"root","crn":"crn:key"}]}`)(w, r)
		},
		"/api/v2/keys/key/policies": jsonResponse(`{"metadata":{"collectionTotal":0},"resources":[]}`),
	})
	client, err := kp.New(kp.ClientConfig{BaseURL: server.URL, Authorization: "Bearer token"}, http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	instance := func(id, region string) models.ServiceInstanceV2 {
		return models.ServiceInstanceV2{MetadataType: &models.MetadataType{ID: "crn:" + id, Guid: id}, Name: id, RegionID: region}
	}
	var g KPGenerator
	if err := g.addInstances(client, "us-south", []models.ServiceInstanceV2{instance("there", "eu-de"), instance("here", "us-south")}); err != nil {
		t.Fatal(err)
	}
	requireResources(t, g.Resources, "ibm_resource_instance crn:here", "ibm_kms_key crn:key")
	// Without a region, the instance can be in the selected one.
	if err := g.addInstances(client, "us-south", []models.ServiceInstanceV2{instance("unknown", "")}); err == nil {
		t.Error("ignored an instance without a region")
	}
}
