// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/IBM-Cloud/bluemix-go/models"
	sat "github.com/IBM-Cloud/container-services-go-sdk/kubernetesserviceapiv1"
	"github.com/IBM/go-sdk-core/v4/core"
	"github.com/IBM/ibm-cos-sdk-go/aws/defaults"
	"github.com/IBM/ibm-cos-sdk-go/aws/session"
	"github.com/IBM/ibm-cos-sdk-go/service/s3"
	kp "github.com/IBM/keyprotect-go-client"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

func TestRoutingTableDiscovery(t *testing.T) {
	const tables = "/vpcs/v1/routing_tables"
	client := newInstanceGroupTestSession(t, map[string]http.HandlerFunc{
		"/vpcs": jsonResponse(`{"vpcs":[{"id":"v1"}]}`),
		tables: func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("start") {
			case "":
				jsonResponse(`{"routing_tables":[{"id":"default","is_default":true,"lifecycle_state":"stable"}],"next":{"href":"https://example.com/?start=two"}}`)(w, r)
			case "two":
				jsonResponse(`{"routing_tables":[{"id":"t2","is_default":false,"lifecycle_state":"stable"},{"id":"t3","lifecycle_state":"deleting"}]}`)(w, r)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		},
		tables + "/default/routes": jsonResponse(`{"routes":[{"id":"r","name":"shared","lifecycle_state":"stable","origin":"user","action":"drop","advertise":false}]}`),
		tables + "/t2/routes": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("start") == "next" {
				jsonResponse(`{"routes":[{"id":"r","name":"shared","lifecycle_state":"stable","origin":"user","action":"delegate_vpc","advertise":true}]}`)(w, r)
				return
			}
			jsonResponse(`{"routes":[{"lifecycle_state":"stable","origin":"service"},{"lifecycle_state":"stable","origin":"learned"},{"lifecycle_state":"deleting","origin":"user"}],"next":{"href":"https://example.com/?start=next"}}`)(w, r)
		},
	})
	var g VPCRoutingTableGenerator
	if err := g.discoverRoutingTables(client, &vpcv1.ListVpcsOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 3 {
		t.Fatalf("want two user routes and one custom table, got %d resources", len(g.Resources))
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		r.Item = map[string]interface{}{"routing_table": r.InstanceState.Attributes["routing_table"]}
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	first, table, last := g.Resources[0], g.Resources[1], g.Resources[2]
	if first.InstanceState.ID != "v1/default/r" || first.Item["routing_table"] != "default" || first.InstanceState.Attributes["action"] != "drop" {
		t.Fatalf("unexpected default-table route: %+v", first)
	}
	attrs := last.InstanceState.Attributes
	if table.InstanceState.ID != "v1/t2" || last.InstanceState.ID != "v1/t2/r" || attrs["vpc"] != "v1" || attrs["routing_table"] != "t2" ||
		attrs["action"] != "delegate_vpc" || attrs["advertise"] != "true" || last.ResourceName == first.ResourceName ||
		last.Item["routing_table"] != "${ibm_is_vpc_routing_table."+table.ResourceName+".routing_table}" {
		t.Fatalf("unexpected custom-table route: %+v", last)
	}
}

func TestCOSBucketPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		switch r.URL.Query().Get("marker") {
		case "":
			_, _ = fmt.Fprint(w, `<ListAllMyBucketsResult><IsTruncated>true</IsTruncated><Buckets><Bucket><Name>a</Name><LocationConstraint>us-south-onerate_active</LocationConstraint></Bucket></Buckets></ListAllMyBucketsResult>`)
		case "a":
			_, _ = fmt.Fprint(w, `<ListAllMyBucketsResult><IsTruncated>false</IsTruncated><Buckets>
				<Bucket><Name>b</Name><LocationConstraint>eu-standard</LocationConstraint></Bucket>
				<Bucket><Name>c</Name><LocationConstraint>ams03-smart</LocationConstraint></Bucket>
				<Bucket><Name>unknown</Name><LocationConstraint>unknown</LocationConstraint></Bucket>
				<Bucket><Name>missing</Name></Bucket></Buckets></ListAllMyBucketsResult>`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	config := defaults.Config().WithRegion("us-south").WithEndpoint(server.URL).WithMaxRetries(0)
	client := s3.New(&session.Session{Config: config, Handlers: defaults.Handlers()})
	var g COSGenerator
	if err := g.addBuckets(client, "crn:instance::"); err != nil {
		t.Fatal(err)
	}
	want := []string{"a:meta:rl:us-south", "b:meta:crl:eu", "c:meta:ssl:ams03"}
	if len(g.Resources) != len(want) {
		t.Fatalf("unexpected bucket inventory: %+v", g.Resources)
	}
	for i, suffix := range want {
		state := g.Resources[i].InstanceState
		if state.ID != "crn:instance:bucket:"+suffix+":public" || state.Attributes["force_delete"] != "false" {
			t.Fatalf("unexpected bucket: %+v", state)
		}
	}
	if g.Resources[0].InstanceState.Attributes["storage_class"] != "onerate_active" || g.Resources[2].InstanceState.Attributes["single_site_location"] != "ams03" {
		t.Fatal("missing location or class for bucket not reconstructed by provider read")
	}
}

func databaseInstances() []models.ServiceInstanceV2 {
	instance := func(id, region, state string) models.ServiceInstanceV2 {
		return models.ServiceInstanceV2{ResourcePlanID: "plan-id", ServiceInstance: models.ServiceInstance{
			MetadataType: &models.MetadataType{ID: "crn:" + id, Guid: id}, Name: "shared", RegionID: region, State: state,
		}}
	}
	return []models.ServiceInstanceV2{
		instance("a", "eu-de", "active"), instance("b", "eu-de", "active"),
		instance("c", "eu-de", "pending_reclamation"), instance("d", "us-south", "active"),
		instance("e", "eu-de", "inactive"), instance("f", "eu-de", "provisioning"),
	}
}

func TestCloudantActiveInstances(t *testing.T) {
	var g CloudantGenerator
	g.addCloudantInstances(databaseInstances(), "eu-de")
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "crn:a" || g.Resources[1].InstanceState.ID != "crn:b" ||
		g.Resources[0].ResourceName == g.Resources[1].ResourceName {
		t.Fatalf("want distinct active instances in eu-de, got %+v", g.Resources)
	}
}

func TestDatabasePlanSelection(t *testing.T) {
	instances := databaseInstances()
	var g DatabaseElasticSearchGenerator
	calls := 0
	err := g.addDatabases(instances, "eu-de", func(id string) (string, error) {
		calls++
		if id != "plan-id" {
			t.Fatalf("plan ID = %q", id)
		}
		return "standard-gen2", nil
	})
	if err != nil || calls != 1 || len(g.Resources) != 2 {
		t.Fatalf("inventory: %v, plan calls: %d, error: %v", g.Resources, calls, err)
	}
	a, b := g.Resources[0], g.Resources[1]
	if a.ResourceName == b.ResourceName || a.InstanceState.ID != "crn:a" || b.InstanceState.ID != "crn:b" || b.InstanceState.Attributes["plan"] != "standard-gen2" {
		t.Fatal("database identity or plan lost")
	}
	failure := errors.New("catalog unavailable")
	err = g.addDatabases(instances, "eu-de", func(string) (string, error) { return "", failure })
	if !errors.Is(err, failure) {
		t.Fatalf("expected catalog error, got %v", err)
	}
}

func TestSatelliteUnassignedHosts(t *testing.T) {
	var g SatelliteControlPlaneGenerator
	g.addControlPlaneHosts("location", []sat.MultishiftQueueNode{
		{ID: core.StringPtr("unassigned")},
		{ID: core.StringPtr("worker"), Assignment: &sat.Assignment{ClusterName: core.StringPtr("worker")}},
		{
			ID:         core.StringPtr("host"),
			Assignment: &sat.Assignment{ClusterName: core.StringPtr("infrastructure")},
			Labels:     map[string]string{"zone": "east", "arch": "x86", "rack": "2"},
		},
	}, nil)
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "location/host" {
		t.Fatalf("unexpected host inventory: %+v", g.Resources)
	}
	labels, ok := g.Resources[0].AdditionalFields["labels"].([]string)
	if !ok || !slices.Equal(labels, []string{"arch=x86", "rack=2", "zone=east"}) {
		t.Fatalf("expected stable host labels, got %v", labels)
	}
}

func TestInstanceOnlyAttachesExistingDataVolumes(t *testing.T) {
	var g InstanceGenerator
	vol := &vpcv1.VolumeReferenceVolumeAttachmentContext{ID: core.StringPtr("volume")}
	g.addDataAttachments("instance", []vpcv1.VolumeAttachment{
		{Type: core.StringPtr("boot"), Volume: vol},
		{Type: core.StringPtr("data"), Status: core.StringPtr("detaching"), Volume: vol},
		{Type: core.StringPtr("data"), Status: core.StringPtr("attached"), ID: core.StringPtr("attachment"), Volume: vol},
	})
	if len(g.Resources) != 1 {
		t.Fatalf("unexpected attachment inventory: %+v", g.Resources)
	}
	s := g.Resources[0].InstanceState
	if s.ID != "instance/attachment" || s.Attributes["volume"] != "volume" || s.Attributes["delete_volume_on_attachment_delete"] != "false" {
		t.Fatalf("unexpected attachment state: %+v", s)
	}
}

type keyPages struct{}

func (keyPages) GetKeys(_ context.Context, limit, offset int) (*kp.Keys, error) {
	keys := &kp.Keys{}
	switch offset {
	case 0:
		for i := range limit {
			id := fmt.Sprint(i)
			keys.Keys = append(keys.Keys, kp.Key{ID: id, Name: id, CRN: "crn:" + id})
		}
	case limit:
		keys.Keys = append(keys.Keys, kp.Key{ID: "last", Name: "last", CRN: "crn:last", Aliases: []string{"alias"}})
	default:
		return nil, fmt.Errorf("unexpected offset %d", offset)
	}
	return keys, nil
}

func (keyPages) GetPolicies(_ context.Context, id string) ([]kp.Policy, error) {
	if id == "last" {
		return []kp.Policy{{}, {}}, nil
	}
	return nil, nil
}

func TestKeyPoliciesHaveOneOwnerPerKey(t *testing.T) {
	var g KPGenerator
	if err := g.addKeys(keyPages{}, "instance"); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range g.Resources {
		counts[r.InstanceInfo.Type+"/"+r.InstanceState.ID]++
	}
	if counts["ibm_kms_key_policies/crn:last"] != 1 || counts["ibm_kms_key_alias/alias:alias:crn:last"] != 1 {
		t.Fatal("alias or policy resource missing or duplicated on second page")
	}
}
