// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const testTags = `{"data":{"actor":{"entity":{"tagsWithMetadata":[{"key":"team","values":[{"mutable":true,"value":"platform"}]}]}}}}`

var testResponses = map[string]string{
	"/v2/alerts_channels.json":        `{"channels":[{"id":1,"name":"channel"}]}`,
	"/v2/alerts_policies.json":        `{"policies":[{"id":2,"name":"policy"}]}`,
	"/v2/alerts_conditions.json":      `{"conditions":[{"id":3,"name":"condition"}]}`,
	"/v2/alerts_nrql_conditions.json": `{"nrql_conditions":[{"id":4,"name":"nrql"}]}`,
	"/v2/alerts/conditions":           `{"data":[{"id":5,"name":"infra","type":"infra_metric"}]}`,
	"/synthetics/api/v4/monitors":     `{"monitors":[{"id":"monitor-id","name":"monitor","type":"SIMPLE","locations":["AWS_US_EAST_1"]}]}`,
	"/graphql":                        testTags,
}

type recordedRequest struct {
	endpoint string
	header   http.Header
}

// recordingTransport answers every request in memory, so a routing regression
// cannot reach a real New Relic host. fail can answer a request first.
type recordingTransport struct {
	requests []recordedRequest
	fail     func(w http.ResponseWriter, r *http.Request) bool
}

func (rt *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	rt.requests = append(rt.requests, recordedRequest{r.URL.Host + r.URL.Path, r.Header.Clone()})
	w := httptest.NewRecorder()
	if rt.fail == nil || !rt.fail(w, r) {
		if body, ok := testResponses[r.URL.Path]; ok {
			_, _ = io.WriteString(w, body)
		} else {
			http.NotFound(w, r)
		}
	}
	return w.Result(), nil
}

func (rt *recordingTransport) endpoints() []string {
	var endpoints []string
	for _, r := range rt.requests {
		endpoints = append(endpoints, r.endpoint)
	}
	slices.Sort(endpoints)
	return slices.Compact(endpoints)
}

// useTransport also clears the SDK's environment overrides.
func useTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	for _, key := range []string{
		"NEW_RELIC_API_KEY", "NEW_RELIC_ACCOUNT_ID", "NEW_RELIC_REGION", "NEW_RELIC_SERVICE_NAME",
		"NEW_RELIC_INFRASTRUCTURE_BASE_URL", "NEW_RELIC_NERDGRAPH_BASE_URL",
		"NEW_RELIC_REST_BASE_URL", "NEW_RELIC_SYNTHETICS_BASE_URL",
	} {
		t.Setenv(key, "")
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = rt
}

func discover(t *testing.T, region, service string) ([]terraformutils.Resource, error) {
	t.Helper()
	var provider NewRelicProvider
	if err := provider.Init([]string{"api-key", "123", region}); err != nil {
		t.Fatal(err)
	}
	if err := provider.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	err := provider.GetService().InitResources()
	return provider.GetService().GetResources(), err
}

func TestDiscoveryUsesSelectedRegion(t *testing.T) {
	const (
		rest       = "api.newrelic.com/v2/"
		graph      = "api.newrelic.com/graphql"
		infra      = "infra-api.newrelic.com/v2/alerts/conditions"
		synthetics = "synthetics.newrelic.com/synthetics/api/v4/monitors"
	)
	for _, tc := range []struct {
		service   string
		endpoints []string // US hosts
		resources int
	}{
		{"alert", []string{rest + "alerts_channels.json", rest + "alerts_conditions.json", rest + "alerts_nrql_conditions.json", rest + "alerts_policies.json"}, 4},
		{"alert_channel", []string{rest + "alerts_channels.json"}, 1},
		{"alert_condition", []string{rest + "alerts_conditions.json", rest + "alerts_nrql_conditions.json", rest + "alerts_policies.json"}, 2},
		{"alert_policy", []string{rest + "alerts_policies.json"}, 1},
		{"infra", []string{rest + "alerts_policies.json", infra}, 1},
		{"synthetics", []string{synthetics}, 1},
		{"tags", []string{graph, rest + "alerts_conditions.json", rest + "alerts_nrql_conditions.json", rest + "alerts_policies.json", synthetics}, 3},
	} {
		for _, region := range []struct{ value, api, infrastructure, monitors string }{
			{"", "api.newrelic.com", "infra-api.newrelic.com", "synthetics.newrelic.com"},
			{"US", "api.newrelic.com", "infra-api.newrelic.com", "synthetics.newrelic.com"},
			{"EU", "api.eu.newrelic.com", "infra-api.eu.newrelic.com", "synthetics.eu.newrelic.com"},
			{"eu", "api.eu.newrelic.com", "infra-api.eu.newrelic.com", "synthetics.eu.newrelic.com"},
			{"JP", "api.jp.newrelic.com", "infra-api.jp.nr-data.net", "synthetics.jp.newrelic.com"},
			{"GOV", "gov-api.newrelic.com", "gov-infra-api.newrelic.com", "synthetics.newrelic.com"},
			{"Staging", "staging-api.newrelic.com", "staging-infra-api.newrelic.com", "staging-synthetics.newrelic.com"},
		} {
			t.Run(tc.service+"/"+region.value, func(t *testing.T) {
				transport := &recordingTransport{}
				useTransport(t, transport)
				resources, err := discover(t, region.value, tc.service)
				if err != nil {
					t.Fatal(err)
				}
				hosts := strings.NewReplacer("infra-api.newrelic.com", region.infrastructure,
					"api.newrelic.com", region.api, "synthetics.newrelic.com", region.monitors)
				var want []string
				for _, endpoint := range tc.endpoints {
					want = append(want, hosts.Replace(endpoint))
				}
				slices.Sort(want)
				if got := transport.endpoints(); !slices.Equal(got, want) {
					t.Errorf("endpoints = %v, want %v", got, want)
				}
				if len(resources) != tc.resources {
					t.Errorf("found %d resources, want %d", len(resources), tc.resources)
				}
			})
		}
	}
}

func discoverMonitors(t *testing.T, filters ...string) ([]string, []importreport.Skip, error) {
	t.Helper()
	useTransport(t, &recordingTransport{fail: func(w http.ResponseWriter, _ *http.Request) bool {
		_, _ = io.WriteString(w, `{"monitors":[
			{"id":"1","name":"ping","type":"SIMPLE","locations":["AWS_US_EAST_1"]},
			{"id":"2","name":"page","type":"BROWSER","locations":["AWS_US_EAST_1","AWS_EU_WEST_1"]},
			{"id":"3","name":"journey","type":"SCRIPT_BROWSER","locations":["AWS_US_EAST_1"]},
			{"id":"4","name":"api","type":"SCRIPT_API","locations":["AWS_US_EAST_1"]},
			{"id":"5","name":"new","type":"QUANTUM","locations":["AWS_US_EAST_1"]},
			{"id":"6","name":"private","type":"SCRIPT_API","locations":["1234-office-A1B"]},
			{"id":"7","name":"mixed","type":"SCRIPT_BROWSER","locations":["AWS_US_EAST_1","1234-office-A1B"]},
			{"id":"8","name":"nowhere","type":"SIMPLE","locations":[]}]}`)
		return true
	}})
	var provider NewRelicProvider
	if err := provider.Init([]string{"api-key", "123", "US"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.InitService("synthetics", false); err != nil {
		t.Fatal(err)
	}
	var skips importreport.Skips
	g := provider.GetService()
	g.CollectSkips(&skips)
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	err := g.InitResources()
	g.InitialCleanup()
	var ids []string
	for _, r := range g.GetResources() {
		ids = append(ids, r.InstanceInfo.Type+" "+r.InstanceState.ID)
	}
	return ids, skips.All(), err
}

// newrelic_synthetics_monitor accepts only the types SIMPLE and BROWSER. The
// provider reads no private location, and requires at least one location.
func TestMonitorTypes(t *testing.T) {
	got, skips, err := discoverMonitors(t)
	want := []string{
		"newrelic_synthetics_monitor 1", "newrelic_synthetics_monitor 2",
		"newrelic_synthetics_script_monitor MTIzfFNZTlRIfE1PTklUT1J8Mw", // 123|SYNTH|MONITOR|3
		"newrelic_synthetics_script_monitor MTIzfFNZTlRIfE1PTklUT1J8NA", // 123|SYNTH|MONITOR|4
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q and %v, want %q", got, err, want)
	}
	if want := []importreport.Skip{
		{Reason: importreport.ReasonUnsupported, Type: "newrelic_synthetics_monitor", Objects: 2},
		{Reason: importreport.ReasonUnsupported, Type: "newrelic_synthetics_script_monitor", Objects: 2},
	}; !slices.Equal(skips, want) {
		t.Errorf("got skips %v, want %v", skips, want)
	}
}

// A filter for one type of monitor must not import the scripts of the other.
func TestMonitorFilters(t *testing.T) {
	const script = "MTIzfFNZTlRIfE1PTklUT1J8Mw" // 123|SYNTH|MONITOR|3
	for filter, want := range map[string]string{
		"synthetics_monitor=1":                "newrelic_synthetics_monitor 1",
		"synthetics_script_monitor=" + script: "newrelic_synthetics_script_monitor " + script,
		// Full type names, too, must reach the cleanup and the credential rules.
		"newrelic_synthetics_monitor=1":                                   "newrelic_synthetics_monitor 1",
		"newrelic_synthetics_script_monitor=" + script:                    "newrelic_synthetics_script_monitor " + script,
		"Type=newrelic_synthetics_script_monitor;Name=id;Value=" + script: "newrelic_synthetics_script_monitor " + script,
	} {
		if got, skips, err := discoverMonitors(t, filter); err != nil || !slices.Equal(got, []string{want}) || len(skips) != 0 {
			t.Errorf("%s: got %q, %v and %v, want %s", filter, got, skips, err, want)
		}
	}
	private := "MTIzfFNZTlRIfE1PTklUT1J8Ng" // 123|SYNTH|MONITOR|6
	for _, prefix := range []string{"", "newrelic_"} {
		if _, _, err := discoverMonitors(t, prefix+"synthetics_script_monitor="+private); err == nil || !strings.Contains(err.Error(), "private locations") {
			t.Errorf("%q: selected a monitor with a private location: got %v", prefix, err)
		}
	}
}

// An exact request for a script with a credential fails instead of skipping it.
func TestSelectedScriptWithCredentialIsRefused(t *testing.T) {
	for _, filter := range []string{"synthetics_script_monitor=guid", "newrelic_synthetics_script_monitor=guid"} {
		g := &SyntheticsGenerator{}
		g.SetProviderName("newrelic")
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		r := terraformutils.NewSimpleResource("guid", "shop", "newrelic_synthetics_script_monitor", "newrelic", nil)
		r.Item = map[string]any{"script": "$http.get('https://probe:hunter2@shop.example.test/');"}
		g.SetResources([]terraformutils.Resource{r})
		if err := g.ApplyCredentialRules(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: got %v and %d resources", filter, err, len(g.GetResources()))
		}
	}
}

// NerdGraph knows entities only by their GUID, and answers null for any other.
func TestTagsUseEntityGUID(t *testing.T) {
	entities := map[string]string{
		"MTIzfFNZTlRIfE1PTklUT1J8bW9uaXRvci1pZA": "team",    // 123|SYNTH|MONITOR|monitor-id
		"MTIzfEFJT1BTfENPTkRJVElPTnwz":           "account", // 123|AIOPS|CONDITION|3
		"MTIzfEFJT1BTfENPTkRJVElPTnw0":           "team",    // 123|AIOPS|CONDITION|4
	}
	useTransport(t, &recordingTransport{fail: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/graphql" {
			return false
		}
		body, _ := io.ReadAll(r.Body)
		for guid, key := range entities {
			if strings.Contains(string(body), `"`+guid+`"`) {
				value := `{"key":"` + key + `","values":[{"mutable":true,"value":"platform"}]}`
				_, _ = io.WriteString(w, `{"data":{"actor":{"entity":{"tagsWithMetadata":[`+value+`,`+value+`]}}}}`)
				return true
			}
		}
		_, _ = io.WriteString(w, `{"data":{"actor":{"entity":null}}}`)
		return true
	}})
	resources, err := discover(t, "US", "tags")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range resources {
		ids = append(ids, r.InstanceState.ID)
	}
	if want := []string{"MTIzfFNZTlRIfE1PTklUT1J8bW9uaXRvci1pZA", "MTIzfEFJT1BTfENPTkRJVElPTnw0"}; !slices.Equal(ids, want) {
		t.Errorf("got %q, want the two entities with their own tags %q", ids, want)
	}
}

// An account ID that does not belong to the key makes every GUID wrong.
func TestTagsOfMissingEntitiesAreReported(t *testing.T) {
	useTransport(t, &recordingTransport{fail: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/graphql" {
			return false
		}
		body, _ := io.ReadAll(r.Body)
		entity := "null"
		if strings.Contains(string(body), `"MTIzfFNZTlRIfE1PTklUT1J8bW9uaXRvci1pZA"`) {
			entity = `{"guid":"MTIzfFNZTlRIfE1PTklUT1J8bW9uaXRvci1pZA","tagsWithMetadata":[]}` // no tags
		}
		_, _ = io.WriteString(w, `{"data":{"actor":{"entity":`+entity+`}}}`)
		return true
	}})
	var provider NewRelicProvider
	if err := provider.Init([]string{"api-key", "123", "US"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.InitService("tags", false); err != nil {
		t.Fatal(err)
	}
	var skips importreport.Skips
	provider.GetService().CollectSkips(&skips)
	err := provider.GetService().InitResources()
	want := []importreport.Skip{{Reason: importreport.ReasonIncompleteDiscovery, Type: "newrelic_entity_tags", Objects: 2}}
	if err != nil || len(provider.GetService().GetResources()) != 0 || !slices.Equal(skips.All(), want) {
		t.Errorf("got %d resources, skips %v and %v, want none and %v", len(provider.GetService().GetResources()), skips.All(), err, want)
	}
}

func TestDiscoveryRequestHeaders(t *testing.T) {
	transport := &recordingTransport{}
	useTransport(t, transport)
	t.Setenv("NEW_RELIC_SERVICE_NAME", "wrapper")
	for _, service := range []string{"infra", "tags"} {
		if _, err := discover(t, "US", service); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range transport.requests {
		if got := r.header.Values("Api-Key"); !slices.Equal(got, []string{"api-key"}) {
			t.Errorf("%s: Api-Key = %q", r.endpoint, got)
		}
		if got := r.header.Values("X-Api-Key"); len(got) != 0 {
			t.Errorf("%s: sent a legacy admin key header", r.endpoint)
		}
		if got := r.header.Get("User-Agent"); !strings.HasPrefix(got, "newrelic/newrelic-client-go/") {
			t.Errorf("%s: User-Agent = %q", r.endpoint, got)
		}
		if got := r.header.Get("NewRelic-Requesting-Services"); got != "wrapper|newrelic-client-go" {
			t.Errorf("%s: NewRelic-Requesting-Services = %q", r.endpoint, got)
		}
	}
}

func TestDiscoveryRequiresAPIKey(t *testing.T) {
	transport := &recordingTransport{}
	useTransport(t, transport)
	var provider NewRelicProvider
	if err := provider.Init([]string{"", "123", "US"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.InitService("synthetics", false); err != nil {
		t.Fatal(err)
	}
	err := provider.GetService().InitResources()
	if err == nil || !strings.Contains(err.Error(), "ConfigPersonalAPIKey") {
		t.Fatalf("missing key error = %v", err)
	}
	if len(transport.requests) != 0 {
		t.Fatal("sent an unauthenticated request")
	}
}

func TestDiscoveryRetriesAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		failures int // leading responses that fail
		requests int
		want     string
	}{
		{"recovers from throttling", http.StatusTooManyRequests, 2, 3, ""},
		{"gives up on throttling", http.StatusTooManyRequests, 10, 4, "giving up after 4 attempt(s)"},
		{"unauthorized", http.StatusUnauthorized, 10, 1, "401 response returned"},
		{"forbidden", http.StatusForbidden, 10, 1, "403 response returned: denied"},
		{"retired endpoint", http.StatusNotFound, 10, 1, "resource not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &recordingTransport{}
			transport.fail = func(w http.ResponseWriter, _ *http.Request) bool {
				if len(transport.requests) > tc.failures {
					return false
				}
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"error":{"title":"denied"}}`)
				return true
			}
			useTransport(t, transport)
			_, err := discover(t, "US", "alert_policy")
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if len(transport.requests) != tc.requests {
				t.Fatalf("sent %d requests, want %d", len(transport.requests), tc.requests)
			}
		})
	}
}

// The documented way to import alerts without the retiring channels endpoint.
func TestAlertGroupsWithoutChannels(t *testing.T) {
	transport := &recordingTransport{fail: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v2/alerts_channels.json" {
			return false
		}
		w.WriteHeader(http.StatusNotFound)
		return true
	}}
	useTransport(t, transport)
	for _, service := range []string{"alert_policy", "alert_condition"} {
		if resources, err := discover(t, "US", service); err != nil || len(resources) == 0 {
			t.Errorf("%s: found %d resources, error %v", service, len(resources), err)
		}
	}
	for _, service := range []string{"alert", "alert_channel"} {
		if _, err := discover(t, "US", service); err == nil {
			t.Errorf("%s: hid the channel failure", service)
		}
	}
}

func TestNewRelicProviderRegion(t *testing.T) {
	t.Setenv("NEW_RELIC_API_KEY", "")
	t.Setenv("NEW_RELIC_ACCOUNT_ID", "")
	for _, tc := range []struct{ arg, env, want string }{
		{"", "", "US"},
		{"", "EU", "EU"},
		{"US", "EU", "US"},
		{"US", "unknown", "US"},
		{"eu", "", "EU"},
		{"jp", "", "JP"},
		{"fedramp", "", "GOV"},
		{"STAGING", "", "Staging"},
		// The SDK would send these to US.
		{"unknown", "", ""},
		{" EU", "", ""},
		{"", "unknown", ""},
		// Known to the SDK but not to the Terraform provider.
		{"local", "", ""},
	} {
		t.Run(tc.arg+"/"+tc.env, func(t *testing.T) {
			t.Setenv("NEW_RELIC_REGION", tc.env)
			provider := NewRelicProvider{APIKey: "old-key", accountID: 456, Region: "EU"}
			err := provider.Init([]string{"api-key", "123", tc.arg})
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "unsupported region") {
					t.Fatalf("Init error = %v, want an unsupported region", err)
				}
				if provider.APIKey != "" || provider.accountID != 0 || provider.Region != "" {
					t.Fatal("failed Init kept provider state")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := provider.GetConfig().GetAttr("region").AsString(); got != tc.want {
				t.Fatalf("refresh region = %q, want %q", got, tc.want)
			}
		})
	}
}
