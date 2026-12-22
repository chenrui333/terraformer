// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"testing"

	"google.golang.org/api/artifactregistry/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/dns/v1"
	"google.golang.org/api/secretmanager/v1"
)

func globalArgs(s interface{ SetArgs(map[string]interface{}) }, region string) {
	s.SetArgs(map[string]interface{}{"project": "demo", "region": compute.Region{Name: region}})
}

func TestComputeOwnership(t *testing.T) {
	ctx := context.Background()
	client, err := compute.NewService(ctx, jsonServer(t, map[string]string{
		"/projects/demo/global/routes": `{"items":[
			{"name":"subnet","routeType":"SUBNET","nextHopNetwork":"n"},{"name":"peer","nextHopPeering":"p"},{"name":"hub","nextHopHub":"h"},
			{"name":"internet","nextHopGateway":"g"},{"name":"tunnel","nextHopVpnTunnel":"v"}]}`,
		"/projects/demo/global/sslCertificates":      `{"items":[{"name":"uploaded","type":"SELF_MANAGED"},{"name":"old"},{"name":"shop","type":"MANAGED"}]}`,
		"/projects/demo/regions/us-central1/routers": `{"items":[{"name":"a","nats":[{"name":"egress"}]},{"name":"b","nats":[{"name":"egress"}]}]}`,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	routes, certificates, routers := RoutesGenerator{}, SslCertificatesGenerator{}, RoutersGenerator{}
	globalArgs(&routes, "")
	globalArgs(&certificates, "")
	globalArgs(&routers, "us-central1")
	if routes.Resources, err = routes.createResources(ctx, client.Routes.List("demo")); err != nil || idList(&routes) != "internet tunnel" {
		t.Errorf("unexpected static routes %v: %v", routes.ids(), err)
	}
	if certificates.Resources, err = certificates.createResources(ctx, client.SslCertificates.List("demo")); err != nil || idList(&certificates) != "shop" {
		t.Errorf("unexpected managed certificates %v: %v", certificates.ids(), err)
	}
	if routers.Resources, err = routers.createResources(ctx, client.Routers.List("demo", "us-central1")); err != nil ||
		idList(&routers) != "a b demo/us-central1/a/egress demo/us-central1/b/egress" {
		t.Errorf("unexpected routers %v: %v", routers.ids(), err)
	}
	if routers.Resources[1].ResourceName == routers.Resources[3].ResourceName {
		t.Error("NAT gateways with one name on two routers share an address")
	}
	if err := routers.ParseFilters([]string{"compute_router_nat=demo/us-central1/a/egress"}); err != nil {
		t.Fatal(err)
	}
	if routers.Resources, err = routers.createResources(ctx, client.Routers.List("demo", "us-central1")); err != nil || len(routers.Resources) != 2 {
		t.Errorf("typed NAT filter retained routers %v: %v", routers.ids(), err)
	}
}

func TestDNSZoneOwnedRecords(t *testing.T) {
	ctx := context.Background()
	const zones = "/dns/v1/projects/demo/managedZones"
	client, err := dns.NewService(ctx, jsonServer(t, map[string]string{
		zones:               `{"managedZones":[{"name":"z","dnsName":"org.","labels":{"team":"a","goog-terraform-provisioned":"true"}}]}`,
		zones + "/z/rrsets": `{"rrsets":[{"name":"org.","type":"SOA"},{"name":"org.","type":"NS"},{"name":"org.org.","type":"NS"},{"name":"org.","type":"A"}]}`,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	g := CloudDNSGenerator{}
	if g.Resources, err = g.createZonesResources(ctx, client, "demo"); err != nil || idList(&g) != "z z/org./A z/org.org./NS" {
		t.Fatalf("unexpected records %v: %v", g.ids(), err)
	}
	attrs := g.Resources[0].InstanceState.Attributes
	if attrs["labels.%"] != "1" || attrs["labels.team"] != "a" || attrs["terraform_labels.%"] != "2" {
		t.Fatalf("zone labels were not seeded: %v", attrs)
	}
	g.Resources[0].Item = map[string]interface{}{"dns_name": "org."}
	for i := range g.Resources[1:] {
		r := &g.Resources[i+1]
		r.Item = map[string]interface{}{"managed_zone": "z", "name": r.InstanceState.Attributes["name"]}
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got := g.Resources[1].Item["name"]; got != "org.${google_dns_managed_zone."+g.Resources[0].ResourceName+".dns_name}" {
		t.Fatalf("zone text inside the host was replaced: %v", got)
	}
}

func TestSecretMetadataOnly(t *testing.T) {
	ctx := context.Background()
	client, err := secretmanager.NewService(ctx, jsonServer(t, map[string]string{
		"/v1/projects/demo/secrets": `{"secrets":[{"name":"projects/42/secrets/db","annotations":{"note":"x"}},{"name":"projects/42/secrets/svc","labels":{"goog-managed-by":"x"}}]}`,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	g := SecretManagerGenerator{}
	if err := g.loadSecrets(ctx, client, "demo"); err != nil || idList(&g) != "projects/demo/secrets/db" {
		t.Fatalf("unexpected secrets %v: %v", g.ids(), err)
	}
	r := &g.Resources[0]
	if attrs := r.InstanceState.Attributes; attrs["annotations.%"] != "1" || attrs["annotations.note"] != "x" {
		t.Errorf("annotations were not seeded: %v", attrs)
	}
	r.InstanceState.Attributes["replication.0.auto.#"], r.Item = "1", map[string]interface{}{}
	if err := g.PostConvertHook(); err != nil || r.Item["replication"] == nil {
		t.Fatalf("automatic replication was dropped: %v", err)
	}
}

// Exact IDs must work without list permission. jsonServer rejects any request
// that the test does not name.
func TestExactLocationIDs(t *testing.T) {
	ctx := context.Background()
	const root = "projects/demo/locations/"
	const ring, repository = root + "us-east1/keyRings/apps", root + "us-east1/repositories/images"
	foreign := ":" + root + "europe-west1/keyRings/apps/cryptoKeys/data:projects/other/locations/us-east1/keyRings/apps/cryptoKeys/data"
	g, err := loadTestKeyRings(t, "us-east1", []string{"kms_crypto_key=" + ring + "/cryptoKeys/data" + foreign, "kms_key_ring=" + ring}, map[string]string{
		"/v1/" + ring: `{"name":"` + ring + `"}`, "/v1/" + ring + "/cryptoKeys/data": `{"name":"` + ring + `/cryptoKeys/data"}`,
	})
	if err != nil || idList(g) != ring+" "+ring+"/cryptoKeys/data" {
		t.Errorf("unexpected keys %v: %v", g.ids(), err)
	}
	for region, want := range map[string]string{"us-east1": repository, "": ""} {
		client, err := artifactregistry.NewService(ctx, jsonServer(t, map[string]string{"/v1/" + repository: `{"name":"` + repository + `"}`})...)
		if err != nil {
			t.Fatal(err)
		}
		r := ArtifactRegistryGenerator{}
		globalArgs(&r, region)
		if err := r.ParseFilters([]string{"artifact_registry_repository=" + repository}); err != nil {
			t.Fatal(err)
		}
		if err := r.loadRepositories(ctx, client, "demo"); err != nil || idList(&r) != want {
			t.Errorf("region %q: unexpected repositories %v: %v", region, r.ids(), err)
		}
	}
	client, err := secretmanager.NewService(ctx, jsonServer(t, map[string]string{"/v1/projects/demo/secrets/db": `{"name":"projects/42/secrets/db"}`})...)
	if err != nil {
		t.Fatal(err)
	}
	s := SecretManagerGenerator{}
	if err := s.ParseFilters([]string{"secret_manager_secret=projects/demo/secrets/db:projects/other/secrets/db"}); err != nil {
		t.Fatal(err)
	}
	if err := s.loadSecrets(ctx, client, "demo"); err != nil || idList(&s) != "projects/demo/secrets/db" {
		t.Errorf("unexpected secrets %v: %v", s.ids(), err)
	}
}

func TestArtifactRegistryLocations(t *testing.T) {
	ctx := context.Background()
	const root = "projects/demo/locations"
	client, err := artifactregistry.NewService(ctx, jsonServer(t, map[string]string{
		"/v1/" + root:                      `{"locations":[{"locationId":"us-central1"},{"locationId":"us"}]}`,
		"/v1/" + root + "/us/repositories": `{"repositories":[{"name":"` + root + `/us/repositories/images"},{"name":"` + root + `/us/repositories/gcf-artifacts","labels":{"goog-managed-by":"cloudfunctions"}}]}`,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	g := ArtifactRegistryGenerator{}
	globalArgs(&g, "")
	if err := g.loadRepositories(ctx, client, "demo"); err != nil || idList(&g) != root+"/us/repositories/images" {
		t.Fatalf("unexpected repositories %v: %v", g.ids(), err)
	}
}
