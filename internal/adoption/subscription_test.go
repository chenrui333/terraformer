// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestSubscriptionScope(t *testing.T) {
	const kind = "aws_sns_topic_subscription"
	const local = "arn:aws:sns:us-east-1:123456789012:orders"
	const foreign = "arn:aws:sns:us-east-1:222222222222:orders"
	const suffix = ":12345678-1234-1234-1234-123456789012"
	const subscription = `{"version":4,"resources":[{"mode":"managed","type":"aws_sns_topic_subscription","name":"orders","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].subscriber","instances":[{"attributes":{"id":%q,"arn":%q,"topic_arn":%q,"owner_id":%q}}]}]}`
	dir := t.TempDir()
	state := func(topic, owner string) string {
		return fmt.Sprintf(subscription, topic+suffix, topic+suffix, topic, owner)
	}
	bound := []string{"1:aws:123456789012:us-east-1"}
	compare := func(c inventory.Collection, data string, bindings []string) (Report, error) {
		t.Helper()
		s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: "us-east-1", Collections: []inventory.Collection{c}}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "subscriber.tfstate")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return CompareSnapshot(s, []string{path}, bindings, nil, "")
	}
	foreignState := state(foreign, "123456789012")
	t.Run("foreign topic on bound subscriber", func(t *testing.T) {
		vpc := inventory.Collection{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc-12345678", Ownership: "account"}}}
		r, err := compare(vpc, foreignState, bound)
		if err != nil || r.OutOfScope != 1 || len(r.Findings) != 1 || r.Findings[0].Status != "unmanaged" || len(outsideStates(&r, "222222222222", "us-east-1", kind, foreign+suffix)) != 0 {
			t.Fatalf("subscription disrupted unrelated review or claimed topic account: %+v, %v", r, err)
		}
	})
	c := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: local + suffix, OwnerAccount: "222222222222", Ownership: "external", Evidence: []string{"foreign-account"}}}}
	t.Run("local topic with foreign subscriber", func(t *testing.T) {
		r, err := compare(c, `{"version":4,"resources":[]}`, bound)
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Account != "222222222222" || r.Findings[0].Status != "controller_or_external" || len(r.Findings[0].Owners) != 0 {
			t.Fatalf("lost external ownership: %+v, %v", r, err)
		}
	})
	t.Run("foreign inventory topic", func(t *testing.T) {
		bad := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: foreign + suffix, OwnerAccount: "222222222222", Ownership: "external"}}}
		if _, err := compare(bad, `{"version":4,"resources":[]}`, bound); err == nil {
			t.Fatal("subscriber owner silently replaced scanned topic scope")
		}
	})
	c.Resources = []inventory.Resource{{ID: local + suffix, Ownership: "account"}}
	t.Run("local subscription", func(t *testing.T) {
		r, err := compare(c, state(local, "123456789012"), bound)
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || len(r.Findings[0].Owners) != 1 {
			t.Fatalf("lost local match: %+v, %v", r, err)
		}
	})
	for _, tc := range []struct {
		name, data string
		bindings   []string
	}{
		{"unbound", foreignState, nil},
		{"missing subscriber", state(foreign, ""), bound},
		{"wrong subscriber", state(foreign, "222222222222"), bound},
		{"foreign region", strings.ReplaceAll(foreignState, "us-east-1", "us-west-2"), bound},
		{"foreign partition", strings.ReplaceAll(foreignState, "arn:aws:", "arn:aws-cn:"), bound},
		{"foreign service", strings.ReplaceAll(foreignState, ":sns:", ":sqs:"), bound},
		{"wrong parent", fmt.Sprintf(subscription, foreign+suffix, foreign+suffix, local, "123456789012"), bound},
		{"conflicting ARN", fmt.Sprintf(subscription, foreign+suffix, local+suffix, foreign, "123456789012"), bound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := compare(c, tc.data, tc.bindings); err == nil {
				t.Fatal("accepted unverified ownership or scope")
			}
		})
	}
}
