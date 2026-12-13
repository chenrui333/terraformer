// SPDX-License-Identifier: Apache-2.0

package kafka

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/kafka/planconfig"
)

// Exercise every public field with a nonzero value: matching struct definitions
// alone would not catch an omission in Config.MarshalJSON.
func TestKafkaPlanPublicFields(t *testing.T) {
	var discovery Config
	value := reflect.ValueOf(&discovery).Elem()
	wire := reflect.TypeFor[planconfig.Config]()
	for i := range value.NumField() {
		field := value.Type().Field(i)
		saved, ok := wire.FieldByName(field.Name)
		if field.Tag.Get("json") == "-" {
			if ok {
				t.Errorf("discovery-only field %s in plan schema", field.Name)
			}
			continue
		}
		if !ok || saved.Type != field.Type {
			t.Fatalf("plan must preserve %s as %s", field.Name, field.Type)
		}
		v := value.Field(i)
		switch v.Kind() {
		case reflect.String:
			v.SetString(field.Name)
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Int:
			v.SetInt(30)
		case reflect.Slice:
			v.Set(reflect.ValueOf([]string{field.Name}))
		default:
			t.Fatalf("provide a test value for %s", field.Name)
		}
	}

	var public planconfig.Config
	if err := json.Unmarshal([]byte(EncodeConfig(discovery)), &public); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	var replay Provider
	if err := replay.InitPlan([]string{string(encoded)}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(discovery, replay.config) {
		t.Fatal("Kafka plan lost public configuration during export or replay")
	}
}

func TestKafkaPlanMissingBrokers(t *testing.T) {
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "different:9092")
	var p Provider
	err := p.InitPlan([]string{`{"KafkaVersion":"2.7.0","Timeout":30}`})
	if err == nil || !strings.Contains(err.Error(), "regenerate the plan") || strings.Contains(err.Error(), "KAFKA_BOOTSTRAP_SERVERS") {
		t.Fatalf("missing saved brokers should require regenerating the plan, got %v", err)
	}
}

func TestKafkaPlanCredentials(t *testing.T) {
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "broker:9092")
	t.Setenv("KAFKA_SASL_PASSWORD", "discovery-only")
	t.Setenv("KAFKA_CLIENT_KEY", "discovery-only")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "/run/discovery-only")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "https://example.org/discovery-only")
	encoded := EncodeConfig(ConfigFromEnv())
	if strings.Contains(encoded, "discovery-only") {
		t.Fatal("encoded configuration retained credentials")
	}
	var p Provider
	if err := p.Init([]string{encoded}); err != nil {
		t.Fatal(err)
	}
	refresh := p.GetConfig()
	assertStringConfigAttr(t, refresh, "sasl_aws_container_authorization_token_file", "/run/discovery-only")
	assertStringConfigAttr(t, refresh, "sasl_aws_container_credentials_full_uri", "https://example.org/discovery-only")
	if strings.Contains(fmt.Sprint(p.GetProviderData()), "discovery-only") {
		t.Fatal("provider configuration retained credentials")
	}
	if err := p.InitPlan([]string{encoded}); err != nil {
		t.Fatal(err)
	}
	if got := p.config; got.SASLPassword != "" || got.ClientKey != "" || got.SASLAWSContainerCredentialsFullURI != "" || got.SASLAWSContainerAuthorizationTokenFile != "" {
		t.Fatal("replay attached environment credentials to saved configuration")
	}
	if !strings.Contains(fmt.Sprint(p.GetProviderData()), "broker:9092") {
		t.Fatal("replay lost the saved broker")
	}
}
