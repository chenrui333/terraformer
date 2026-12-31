// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestAlertChannelsWithCredentialsAreNotImported(t *testing.T) {
	const channel = "newrelic_alert_channel"
	config := func(field, value string) map[string]any {
		return map[string]any{"name": "ops", "config": []map[string]any{{field: value}}}
	}
	cases := []credentialtest.Case{
		{Name: "key", Type: channel, Skipped: true, Item: config("key", credentialtest.Canary)},
		{Name: "webhook URL", Type: channel, Skipped: true, Item: config("base_url", "https://example.com/"+credentialtest.Canary)},
		{Name: "webhook payload", Type: channel, Skipped: true, Item: config("payload_string", `{"token":"`+credentialtest.Canary+`"}`)},
		{Name: "route", Type: channel, Item: config("route_key", "platform")},
		{Name: "email", Type: channel, Item: config("recipients", "ops@example.com")},
	}
	// Both services discover channels.
	credentialtest.Run(t, "newrelic", func() terraformutils.ServiceGenerator { return &AlertChannelGenerator{} }, cases)
	credentialtest.Run(t, "newrelic", func() terraformutils.ServiceGenerator { return &AlertGenerator{} }, cases)
}

func TestScriptsWithCredentialsAreNotImported(t *testing.T) {
	const monitor = "newrelic_synthetics_script_monitor"
	script := func(text string) map[string]any {
		return map[string]any{"name": "shop", "type": "SCRIPT_API", "script": text}
	}
	credentialtest.Run(t, "newrelic", func() terraformutils.ServiceGenerator { return &SyntheticsGenerator{} }, []credentialtest.Case{
		{Name: "private key", Type: monitor, Skipped: true, Item: script("const key = `-----BEGIN PRIVATE KEY-----\n" + credentialtest.Canary + "`;")},
		{Name: "URL with a password", Type: monitor, Skipped: true, Item: script("$http.get('https://probe:" + credentialtest.Canary + "@shop.example.test/');")},
		{Name: "secure credential", Type: monitor, Item: script("$http.get('https://shop.example.test/', {headers: {'X-Key': $secure.SHOP_KEY}});")},
	})
}

func TestConditionsWithoutOptionalNumbers(t *testing.T) {
	for _, service := range []terraformutils.ServiceGenerator{&AlertGenerator{}, &AlertConditionGenerator{}} {
		classic := terraformutils.NewSimpleResource("1:2", "cpu", "newrelic_alert_condition", "newrelic", nil)
		classic.Item = map[string]any{"name": "cpu", "violation_close_timer": "0"}
		nrql := terraformutils.NewSimpleResource("1:3", "errors", "newrelic_nrql_alert_condition", "newrelic", nil)
		nrql.Item = map[string]any{
			"name": "errors", "expiration_duration": "0",
			"critical": []any{map[string]any{"duration": "0", "threshold": "0"}}, "warning": []any{map[string]any{"duration": "5"}},
		}
		service.SetResources([]terraformutils.Resource{classic, nrql})
		if err := service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		got := []map[string]any{service.GetResources()[0].Item, service.GetResources()[1].Item}
		want := []map[string]any{{"name": "cpu"}, {
			"name": "errors", "critical": []any{map[string]any{"threshold": "0"}}, "warning": []any{map[string]any{"duration": "5"}},
		}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%T: configuration = %v, want %v", service, got, want)
		}
	}
}
