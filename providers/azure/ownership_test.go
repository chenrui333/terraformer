// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

// Serve ARM responses by path. An unknown path fails discovery, and an empty
// body denies it.
type armResponses map[string]string

func (tr armResponses) Do(req *http.Request) (*http.Response, error) {
	body, ok := tr[req.URL.Path]
	if !ok {
		return nil, fmt.Errorf("unexpected ARM request: %s", req.URL.Path)
	}
	status := http.StatusOK
	if body == "" {
		status, body = http.StatusForbidden, `{"error":{"code":"AuthorizationFailed"}}`
	}
	return &http.Response{Request: req, StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func discoverARM(t *testing.T, selector, group string, responses armResponses, filters ...string) ([]terraformutils.Resource, error) {
	t.Helper()
	opts := &arm.ClientOptions{DisableRPRegistration: true}
	opts.Transport = responses
	opts.Retry.MaxRetries = -1
	p := &AzureProvider{config: providerConfig{SubscriptionID: "sub", TenantID: "tenant"}, resourceGroup: group, clientOptions: opts,
		credential: &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}}}
	if err := p.InitService(selector, false); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	err := p.Service.InitResources()
	p.Service.InitialCleanup()
	return p.Service.GetResources(), err
}

func armIDs(resources []terraformutils.Resource) string {
	ids := make([]string, 0, len(resources))
	for _, r := range resources {
		ids = append(ids, r.InstanceState.ID)
	}
	slices.Sort(ids)
	return strings.Join(ids, "\n")
}

const testNetwork = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Network/"

func TestDNSRecordOwnership(t *testing.T) {
	responses := armResponses{"/subscriptions/sub/providers/Microsoft.Network/dnszones": `{"value":[
		{"id":"/subscriptions/sub/resourcegroups/rg/providers/Microsoft.Network/dnszones/a.org","name":"a.org"},
		{"id":"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Network/dnszones/b.org","name":"b.org"}]}`, "/subscriptions/sub/resourcegroups": `{"value":[{"name":"rg"}]}`}
	records := `{"value":[{"name":"@","type":"Microsoft.Network/dnszones/SOA"},{"name":"@","type":"Microsoft.Network/dnszones/NS"},
		{"name":"dev","type":"Microsoft.Network/dnszones/NS"},{"name":"www","type":"Microsoft.Network/dnszones/A"}]}`
	a, b := testNetwork+"dnsZones/a.org", testNetwork+"dnsZones/b.org"
	responses[a+"/all"], responses[b+"/all"] = records, records
	resources, err := discoverARM(t, "dns", "", responses)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Join([]string{a, a + "/A/www", a + "/NS/dev", b, b + "/A/www", b + "/NS/dev"}, "\n"); armIDs(resources) != want {
		t.Fatalf("got\n%s\nwant\n%s", armIDs(resources), want)
	}
	seen := make(map[string]bool)
	for _, r := range resources {
		if seen[r.InstanceInfo.Id] || r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
			t.Errorf("records of two zones share %s", r.InstanceInfo.Id)
		}
		seen[r.InstanceInfo.Id] = true
	}
	// An exact ID in ARM's own casing must not read the other zone.
	delete(responses, b+"/all")
	filtered, err := discoverARM(t, "dns", "", responses, "dns_a_record="+strings.Replace(a, "dnsZones", "dnszones", 1)+"/A/www")
	if err != nil || armIDs(filtered) != a+"/A/www" {
		t.Fatalf("unexpected filtered records %q: %v", armIDs(filtered), err)
	}
	// A denied zone must not be published as an empty one.
	responses[b+"/all"] = ""
	if _, err := discoverARM(t, "dns", "", responses); err == nil {
		t.Error("ignored a denied record listing")
	}
}

func TestPrivateDNSSystemRecords(t *testing.T) {
	const groups = "/subscriptions/sub/resourcegroups"
	zone, managed := testNetwork+"privateDnsZones/corp", "/subscriptions/sub/resourceGroups/MC_x/providers/Microsoft.Network/privateDnsZones/aks"
	responses := armResponses{
		groups: `{"value":[{"name":"rg"},{"name":"mc_x","managedBy":"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/x"}]}`,
		"/subscriptions/sub/providers/Microsoft.Network/privateDnsZones": `{"value":[{"id":"` + zone + `","name":"corp"},{"id":"` + managed + `","name":"aks"}]}`,
		zone + "/aLL":                 `{"value":[{"name":"vm","type":"Microsoft.Network/privateDnsZones/A","properties":{"isAutoRegistered":true}},{"name":"api","type":"Microsoft.Network/privateDnsZones/A","properties":{"isAutoRegistered":false}}]}`,
		zone + "/virtualNetworkLinks": `{"value":[{"name":"hub"}]}`,
	}
	resources, err := discoverARM(t, "private_dns", "", responses)
	if want := strings.Join([]string{zone, zone + "/A/api", zone + "/virtualNetworkLinks/hub"}, "\n"); err != nil || armIDs(resources) != want {
		t.Fatalf("got\n%s\nwant\n%s\n%v", armIDs(resources), want, err)
	}
	// An exact child also selects its zone in a managed group.
	responses[managed+"/aLL"] = `{"value":[{"name":"api","type":"Microsoft.Network/privateDnsZones/A"}]}`
	resources, err = discoverARM(t, "private_dns", "", responses, "private_dns_a_record="+managed+"/A/api")
	if err != nil || armIDs(resources) != managed+"/A/api" {
		t.Fatalf("exact record in a managed group was not selected: %q, %v", armIDs(resources), err)
	}
	responses[groups] = ""
	if _, err := discoverARM(t, "private_dns", "", responses); err == nil {
		t.Error("ignored a denied resource group listing")
	}
}

func TestLoadBalancerNatRules(t *testing.T) {
	lb := testNetwork + "loadBalancers/edge"
	resources, err := discoverARM(t, "load_balancer", "rg", armResponses{
		testNetwork + "loadBalancers": `{"value":[{"id":"` + lb + `","name":"edge"}]}`,
		lb + "/inboundNatRules":       `{"value":[{"name":"ssh"},{"name":"range"},{"name":"pool.0","properties":{"backendIPConfiguration":{"id":"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Compute/virtualMachineScaleSets/web/virtualMachines/0"}}}]}`,
	}, "Type=lb_nat_rule;Name=protocol;Value=Tcp")
	if err != nil || armIDs(resources) != lb+"/inboundNatRules/range\n"+lb+"/inboundNatRules/ssh" || resources[0].InstanceState.Attributes["loadbalancer_id"] != lb {
		t.Fatalf("unexpected NAT rules %q: %v", armIDs(resources), err)
	}
	g := &LoadBalancerGenerator{}
	resources[0].Item = map[string]any{"frontend_port": "22", "frontend_port_start": "0", "frontend_port_end": json.Number("0")}
	resources[1].Item = map[string]any{"frontend_port": "0", "frontend_port_start": "50", "frontend_port_end": "60", "backend_address_pool_id": "pool"}
	g.SetResources(resources)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(resources[0].Item) != 1 || resources[1].Item["frontend_port"] != nil || resources[1].Item["frontend_port_end"] != "60" {
		t.Fatalf("conflicting port arguments remain: %v %v", resources[0].Item, resources[1].Item)
	}
}

func TestRoleAssignmentScope(t *testing.T) {
	const suffix = "/providers/Microsoft.Authorization/roleAssignments"
	grant := func(scope, name string) string {
		return fmt.Sprintf(`{"id":%q,"name":%q,"properties":{"scope":%q}}`, strings.TrimSuffix(scope, "/")+suffix+"/"+name, name, scope)
	}
	const sub, rg = "/subscriptions/sub", "/subscriptions/sub/resourceGroups/rg"
	body := `{"value":[` + strings.Join([]string{grant("/", "root"), grant("/providers/Microsoft.Management/managementGroups/m", "mg"),
		grant(sub, "s"), grant("/subscriptions/sub2", "other"), grant(rg, "g"), grant(rg+"2", "sibling"), grant(rg+"/providers/P/t/n", "r")}, ",") + `]}`
	resources, err := discoverARM(t, "role_assignment", "rg", armResponses{rg + suffix: body})
	if want := rg + suffix + "/g\n" + rg + "/providers/P/t/n" + suffix + "/r"; err != nil || armIDs(resources) != want {
		t.Fatalf("got\n%s\nwant\n%s\n%v", armIDs(resources), want, err)
	}
	resources, err = discoverARM(t, "role_assignment", "", armResponses{sub + suffix: body, sub + "/resourcegroups": `{"value":[{"name":"rg"},{"name":"rg2","managedBy":"team"}]}`})
	if err != nil || len(resources) != 4 {
		t.Fatalf("unexpected subscription grants\n%s\n%v", armIDs(resources), err)
	}
	if _, err = discoverARM(t, "role_assignment", "", armResponses{sub + suffix: body, sub + "/resourcegroups": `{"value":[{"name":"rg"}]}`}); err == nil {
		t.Fatal("accepted a grant in a group that the listing omitted")
	}
	managed := armResponses{sub + suffix: body, sub + "/resourcegroups": `{"value":[{"name":"rg2"},{"name":"rg","managedBy":"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/c"}]}`}
	if resources, err = discoverARM(t, "role_assignment", "", managed); err != nil || armIDs(resources) != sub+suffix+"/s\n"+rg+"2"+suffix+"/sibling" {
		t.Fatalf("unexpected unmanaged grants\n%s\n%v", armIDs(resources), err)
	}
	for _, tt := range []struct{ id, want string }{
		{strings.ToLower(rg + "2" + suffix + "/sibling"), rg + "2" + suffix + "/sibling"},
		{rg + suffix + "/g", ""},
		{"/providers/Microsoft.Management/managementGroups/m" + suffix + "/mg", ""},
	} {
		// No list is available here: exact IDs read only what they name.
		exact := armResponses{tt.id: grant(rg+"2", "sibling"), sub + "/resourcegroups/rg2": `{"name":"rg2"}`}
		if tt.want == "" {
			exact = armResponses{tt.id: grant(rg, "g"), sub + "/resourcegroups/rg": `{"name":"rg","managedBy":"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/c"}`}
		}
		resources, err = discoverARM(t, "role_assignment", "", exact, "role_assignment="+tt.id)
		if (err == nil) != (tt.want != "") || (err == nil && armIDs(resources) != tt.want) {
			t.Errorf("selected %s: got %q, %v", tt.id, armIDs(resources), err)
		}
	}
}

func TestSystemOwnedInventory(t *testing.T) {
	const workspaces = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.OperationalInsights/workspaces"
	const hub = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.EventHub/namespaces"
	for _, tt := range []struct {
		selector  string
		responses armResponses
		want      string
	}{
		{"log_analytics", armResponses{workspaces: `{"value":[{"id":"` + workspaces + `/DefaultWorkspace-sub-EUS","name":"DefaultWorkspace-sub-EUS"},
			{"id":"` + strings.Replace(workspaces, "Microsoft.O", "microsoft.o", 1) + `/audit","name":"audit"}]}`}, workspaces + "/audit"},
		{"network_interface", armResponses{testNetwork + "networkInterfaces": `{"value":[{"id":"` + testNetwork + `networkInterfaces/pe","name":"pe","properties":{"privateEndpoint":{"id":"x"}}},
			{"id":"` + testNetwork + `networkInterfaces/app","name":"app"}]}`}, testNetwork + "networkInterfaces/app"},
		{"eventhub", armResponses{hub: `{"value":[{"id":"` + hub + `/n","name":"n"}]}`, hub + "/n/authorizationRules": `{"value":[]}`,
			hub + "/n/eventhubs":                  `{"value":[{"id":"` + hub + `/n/eventhubs/e","name":"e"}]}`,
			hub + "/n/eventhubs/e/consumergroups": `{"value":[{"id":"` + hub + `/n/eventhubs/e/consumergroups/$Default","name":"$Default"}]}`},
			hub + "/n\n" + hub + "/n/eventhubs/e"},
	} {
		resources, err := discoverARM(t, tt.selector, "rg", tt.responses)
		if err != nil || armIDs(resources) != tt.want {
			t.Errorf("%s: got\n%s\nwant\n%s\n%v", tt.selector, armIDs(resources), tt.want, err)
		}
	}
}

func TestSynapseHubError(t *testing.T) {
	const synapse = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Synapse/"
	if _, err := discoverARM(t, "synapse", "rg", armResponses{synapse + "workspaces": `{"value":[]}`, synapse + "privateLinkHubs": ""}); err == nil {
		t.Fatal("ignored a denied private link hub listing")
	}
}

func TestAttributeBlocksComplete(t *testing.T) {
	for selector, tt := range map[string]struct{ kind, field, empty string }{
		"keyvault":  {"azurerm_key_vault", "access_policy", "storage_permissions"},
		"container": {"azurerm_container_registry", "network_rule_set", "ip_rule"},
	} {
		p := &AzureProvider{}
		if err := p.InitService(selector, false); err != nil {
			t.Fatal(err)
		}
		r := terraformutils.NewSimpleResource("r", "r", tt.kind, "azurerm", nil)
		object := map[string]any{"key_permissions": []any{"Get"}}
		r.Item = map[string]any{tt.field: []any{object}}
		p.Service.SetResources([]terraformutils.Resource{r})
		if err := p.Service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if empty, ok := object[tt.empty].([]any); !ok || len(empty) != 0 || len(object["key_permissions"].([]any)) != 1 {
			t.Errorf("%s object is incomplete: %v", tt.field, object)
		}
	}
}

func TestComputedSecretsRemoved(t *testing.T) {
	p := &AzureProvider{}
	if err := p.InitService("container", false); err != nil {
		t.Fatal(err)
	}
	registry := terraformutils.NewSimpleResource("r", "r", "azurerm_container_registry", "azurerm", nil)
	registry.InstanceState.Attributes["admin_password"] = "unsafe"
	registry.InstanceState.Attributes["login_server"] = "keep"
	registry.InstanceState.SetTypedAttributes([]byte(`{"admin_password":"unsafe","login_server":"keep"}`))
	registry.Item = map[string]any{"admin_password": "unsafe", "tags": map[string]any{"note": "${orders}"}}
	resources := []terraformutils.Resource{registry}
	for name, attrs := range map[string]map[string]string{
		"plain": {"service_uri": "https://hook.example.org/x", "custom_headers.%": "0"}, "header": {"service_uri": "https://x", "custom_headers.Authorization": "unsafe"},
		"query": {"service_uri": "https://x/?code=unsafe"}, "user": {"service_uri": "https://u:unsafe@x"},
	} {
		resources = append(resources, terraformutils.NewResource(name, name, "azurerm_container_registry_webhook", "azurerm", attrs, nil, nil))
	}
	p.Service.SetResources(resources)
	p.Service.PostRefreshCleanup()
	if err := credentialtest.Convert(p.Service); err != nil {
		t.Fatal(err)
	}
	if tags := p.Service.GetResources()[0].Item["tags"].(map[string]any); tags["note"] != "$${orders}" {
		t.Errorf("tag would be evaluated as an expression: %v", tags)
	}
	raw, err := json.Marshal(p.Service.GetResources())
	if err != nil || strings.Contains(string(raw), "unsafe") || !strings.Contains(string(raw), "keep") || armIDs(p.Service.GetResources()) != "plain\nr" {
		t.Fatalf("credentials remain or settings were lost: %s %v", raw, err)
	}
}
