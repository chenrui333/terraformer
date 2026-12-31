// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/ibm-cos-sdk-go-v2/service/s3"
	kp "github.com/IBM/keyprotect-go-client"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestVPNPolicyConfiguration(t *testing.T) {
	for _, tc := range []struct {
		generator terraformutils.ServiceGenerator
		group     string
		groups    string
		sentinel  string
		first     string
		second    string
	}{
		{&IkeGenerator{}, "dh_group", "dh_groups", "65535", "19", "14"},
		{&IpsecGenerator{}, "pfs", "pfs_groups", "multiple", "group_19", "group_14"},
	} {
		t.Run(tc.group, func(t *testing.T) {
			tc.generator.SetResources([]terraformutils.Resource{
				{Item: map[string]interface{}{
					"authentication_algorithm": "multiple", "authentication_algorithms": []interface{}{"sha384", "sha256"},
					"encryption_algorithm": "aes256", "encryption_algorithms": []interface{}{"aes256"},
					tc.group: tc.sentinel, tc.groups: []interface{}{tc.first, tc.second},
				}},
				{Item: map[string]interface{}{
					"authentication_algorithm": "sha256", "encryption_algorithm": "aes256", tc.group: tc.first,
				}},
			})
			if err := tc.generator.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			resources := tc.generator.GetResources()
			want := map[string]interface{}{
				"authentication_algorithms": []interface{}{"sha384", "sha256"},
				"encryption_algorithms":     []interface{}{"aes256"},
				tc.groups:                   []interface{}{tc.first, tc.second},
			}
			if !reflect.DeepEqual(resources[0].Item, want) {
				t.Errorf("ordered policy options: got %v, want %v", resources[0].Item, want)
			}
			legacy := resources[1].Item
			if legacy["authentication_algorithm"] != "sha256" || legacy["encryption_algorithm"] != "aes256" || legacy[tc.group] != tc.first {
				t.Errorf("lost scalar-only policy options: %v", legacy)
			}
		})
	}
}

func TestRoutingTableDiscovery(t *testing.T) {
	const tables = "/vpcs/v1/routing_tables"
	client := newInstanceGroupTestSession(t, map[string]http.HandlerFunc{
		"/vpcs": jsonResponse(`{"vpcs":[{"id":"v1"}]}`),
		tables: func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("start") {
			case "":
				jsonResponse(`{"routing_tables":[{"id":"default","is_default":true,"lifecycle_state":"stable"}],"next":{"href":"https://example.com/?start=two"}}`)(w, r)
			case "two":
				jsonResponse(`{"routing_tables":[{"id":"t2","is_default":false,"lifecycle_state":"stable"},{"id":"t3","is_default":false,"lifecycle_state":"deleting"}]}`)(w, r)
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
			jsonResponse(`{"routes":[{"id":"service","lifecycle_state":"stable","origin":"service"},{"id":"learned","lifecycle_state":"stable","origin":"learned"},{"id":"deleting","lifecycle_state":"deleting","origin":"user"}],"next":{"href":"https://example.com/?start=next"}}`)(w, r)
		},
	})
	var g VPCRoutingTableGenerator
	var skips importreport.Skips
	g.CollectSkips(&skips)
	if err := g.discoverRoutingTables(client, &vpcv1.ListVpcsOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := []importreport.Skip{
		{Reason: importreport.ReasonDeleted, Type: "ibm_is_vpc_routing_table", Objects: 1},
		{Reason: importreport.ReasonDeleted, Type: "ibm_is_vpc_routing_table_route", Objects: 1, Lists: 1},
	}; !slices.Equal(skips.All(), want) {
		t.Fatalf("got skips %v, want %v", skips.All(), want)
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

func newTestCOSClient(t *testing.T, list http.HandlerFunc) *s3.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /identity/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("apikey") != "test-key" {
			t.Error("missing COS API key")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"test-token","token_type":"Bearer","expires_in":3600,"expiration":%d}`, time.Now().Add(time.Hour).Unix())
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("extended") || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("ibm-service-instance-id") != "crn:instance::" {
			t.Error("missing extended listing, IAM authorization or COS instance header")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		list(w, r)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("IBMCLOUD_IAM_API_ENDPOINT", server.URL)
	client, err := newCOSClient("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestCOSRejectsUntrustedIAMCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("sent a request to an untrusted IAM endpoint")
	}))
	defer server.Close()
	t.Setenv("IBMCLOUD_IAM_API_ENDPOINT", server.URL)
	client, err := newCOSClient("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var g COSGenerator
	err = g.addBuckets(client, "crn:instance::")
	var certErr *tls.CertificateVerificationError
	if !errors.As(err, &certErr) {
		t.Fatalf("expected IAM certificate verification failure, got %v", err)
	}
}

func TestCOSBucketPages(t *testing.T) {
	client := newTestCOSClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("marker") {
		case "":
			_, _ = fmt.Fprint(w, `<ListAllMyBucketsResult><IsTruncated>true</IsTruncated><Buckets>
				<Bucket><Name>a</Name><LocationConstraint>us-south-onerate_active</LocationConstraint></Bucket>
				<Bucket><Name>aa</Name><LocationConstraint>unsupported</LocationConstraint></Bucket></Buckets></ListAllMyBucketsResult>`)
		case "aa":
			_, _ = fmt.Fprint(w, `<ListAllMyBucketsResult><IsTruncated>false</IsTruncated><Buckets>
				<Bucket><Name>b</Name><LocationConstraint>eu-standard</LocationConstraint></Bucket>
				<Bucket><Name>c</Name><LocationConstraint>ams03-smart</LocationConstraint></Bucket>
				<Bucket><Name>unknown</Name><LocationConstraint>unknown</LocationConstraint></Bucket>
				<Bucket><Name>missing</Name></Bucket></Buckets></ListAllMyBucketsResult>`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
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

func TestCOSBucketPageErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"empty", http.StatusOK, `<ListAllMyBucketsResult><IsTruncated>true</IsTruncated></ListAllMyBucketsResult>`},
		{"repeated", http.StatusOK, `<ListAllMyBucketsResult><IsTruncated>true</IsTruncated><Buckets><Bucket><Name>a</Name></Bucket></Buckets></ListAllMyBucketsResult>`},
		{"denied", http.StatusForbidden, `<Error><Code>AccessDenied</Code><Message>Denied</Message></Error>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := newTestCOSClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls > 2 {
					t.Error("retried an invalid page")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.URL.Query().Get("marker") == "" {
					_, _ = fmt.Fprint(w, `<ListAllMyBucketsResult><IsTruncated>true</IsTruncated><Buckets><Bucket><Name>a</Name></Bucket></Buckets></ListAllMyBucketsResult>`)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			})
			var g COSGenerator
			err := g.addBuckets(client, "crn:instance::")
			if tc.status == http.StatusForbidden {
				var apiErr smithy.APIError
				if !errors.As(err, &apiErr) || apiErr.ErrorCode() != "AccessDenied" {
					t.Fatalf("expected second-page AccessDenied, got %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "marker") {
				t.Fatalf("expected a pagination error, got %v", err)
			}
		})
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

// skippedInstances counts the instances of databaseInstances in eu-de that are
// not active.
func skippedInstances(resourceType string) []importreport.Skip {
	return []importreport.Skip{
		{Reason: importreport.ReasonDeleted, Type: resourceType, Objects: 1},
		{Reason: importreport.ReasonNotReady, Type: resourceType, Objects: 2},
	}
}

func TestCloudantActiveInstances(t *testing.T) {
	var g CloudantGenerator
	var skips importreport.Skips
	g.CollectSkips(&skips)
	g.addCloudantInstances(databaseInstances(), "eu-de")
	if want := skippedInstances("ibm_cloudant"); !slices.Equal(skips.All(), want) {
		t.Fatalf("got skips %v, want %v", skips.All(), want)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "crn:a" || g.Resources[1].InstanceState.ID != "crn:b" ||
		g.Resources[0].ResourceName == g.Resources[1].ResourceName {
		t.Fatalf("want distinct active instances in eu-de, got %+v", g.Resources)
	}
}

func TestDatabasePlanSelection(t *testing.T) {
	instances := databaseInstances()
	var g DatabaseElasticSearchGenerator
	var skips importreport.Skips
	g.CollectSkips(&skips)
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
	if want := skippedInstances("ibm_database"); !slices.Equal(skips.All(), want) {
		t.Fatalf("got skips %v, want %v", skips.All(), want)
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

func TestSatelliteControlPlaneDiscovery(t *testing.T) {
	const prefix = "/global/v2/satellite/"
	clusterCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("Accept") != "application/json" {
			t.Error("expected authenticated Satellite GET")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.RequestURI() {
		case prefix + "getControllers":
			jsonResponse(`[{"id":"a","name":"first","deployments":{}},{"id":"b","name":"second","deployments":{}},
				{"id":"c","name":"skipped","deployments":{"message":"error R0037"}},{"id":"d","name":"missing"}]`)(w, r)
		case prefix + "hostqueue/getHosts?controller=a":
			jsonResponse(`[{"id":"unassigned"},{"id":"worker","assignment":{"clusterName":"worker"}},
				{"id":"host","assignment":{"clusterName":"infrastructure"},"labels":{"zone":"east","arch":"x86","rack":"2"}}]`)(w, r)
		case prefix + "hostqueue/getHosts?controller=b":
			jsonResponse(`[]`)(w, r)
		case prefix + "getClusters":
			clusterCalls++
			jsonResponse(`[{"id":"one","location":"first"},{"id":"two","location":"b"},{"id":"excluded","location":"c"}]`)(w, r)
		default:
			t.Errorf("unexpected Satellite request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	server.Config.Handler = throttleFirst(server.Config.Handler)
	t.Setenv("IBMCLOUD_SATELLITE_API_ENDPOINT", server.URL+"/global/")
	var g SatelliteControlPlaneGenerator
	if err := g.discoverSatellite("Bearer test-token"); err != nil {
		t.Fatal(err)
	}
	if clusterCalls != 1 || len(g.Resources) != 5 {
		t.Fatalf("cluster calls = %d, resources = %d", clusterCalls, len(g.Resources))
	}
	for i, id := range []string{"a", "a/host", "b", "one", "two"} {
		if got := g.Resources[i].InstanceState.ID; got != id {
			t.Errorf("resource %d: ID = %q, want %q", i, got, id)
		}
	}
	for i, parent := range map[int]int{1: 0, 3: 0, 4: 2} {
		deps, ok := g.Resources[i].AdditionalFields["depends_on"].([]string)
		if !ok || !slices.Equal(deps, []string{"ibm_satellite_location." + g.Resources[parent].ResourceName}) {
			t.Errorf("wrong parent for resource %d: %v", i, deps)
		}
	}
	if g.Resources[3].InstanceState.Attributes["location"] != "a" || g.Resources[4].InstanceState.Attributes["location"] != "b" {
		t.Fatal("expected cluster locations to resolve to controller IDs")
	}
	labels, ok := g.Resources[1].AdditionalFields["labels"].([]string)
	if !ok || !slices.Equal(labels, []string{"arch=x86", "rack=2", "zone=east"}) {
		t.Fatalf("expected stable host labels, got %v", labels)
	}
}

func TestSatelliteListErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"denied", http.StatusForbidden, `{"error":"forbidden"}`},
		{"invalid", http.StatusOK, `{"items":[]}`},
		{"missing", http.StatusOK, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("expected bearer authorization for a raw token")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			t.Setenv("IBMCLOUD_SATELLITE_API_ENDPOINT", server.URL)
			var g SatelliteControlPlaneGenerator
			if err := g.discoverSatellite("test-token"); err == nil {
				t.Fatal("accepted invalid Satellite inventory")
			}
		})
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
