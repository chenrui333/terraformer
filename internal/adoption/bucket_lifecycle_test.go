// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const lifecycleType = "aws_s3_bucket_lifecycle_configuration"

func lifecycleReview(t *testing.T, instances ...string) (Report, error) {
	t.Helper()
	for i := range instances {
		instances[i] = lifecycleType + " " + instances[i]
	}
	row := identityRows(lifecycleType, "audit")
	row.Resources[0].Ownership = "unknown"
	return CompareSnapshot(identitySnapshot(t, "us-east-1", row), []string{identityState(t, "", instances...)},
		[]string{"1:aws:" + testAccount + ":us-east-1"}, []string{"1:" + lifecycleType + ".new=audit"}, "")
}

func TestBucketLifecycleOwners(t *testing.T) {
	const plain = `"attributes":{"id":"audit","bucket":"audit","expected_bucket_owner":""},"identity":{"account_id":"` + testAccount + `","bucket":"audit","region":"us-east-1"}`
	const suffixed = `"attributes":{"id":"audit,` + testAccount + `","bucket":"audit","expected_bucket_owner":"` + testAccount + `"}`
	for name, tc := range map[string]struct {
		instances []string
		want      string
	}{
		"plain":     {[]string{plain}, "managed"},
		"suffixed":  {[]string{suffixed}, "managed"},
		"duplicate": {[]string{plain, suffixed}, "duplicate_owners"},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := lifecycleReview(t, tc.instances...)
			if err != nil {
				t.Fatal(err)
			}
			if r.Unsupported != 0 || len(r.Findings) != 1 || r.Findings[0].Status != tc.want || len(r.Findings[0].Owners) != len(tc.instances) {
				t.Fatalf("want %s: %+v", tc.want, r)
			}
			// The bucket resource can configure the same rules inline.
			if f := r.Findings[0]; f.Block != "" || f.Withheld != "state_matching_only" {
				t.Fatalf("proposed adoption of a bucket setting: %+v", f)
			}
		})
	}
}

func TestBucketLifecycleConflicts(t *testing.T) {
	for name, instance := range map[string]string{
		"owner suffix":   `"attributes":{"id":"audit,210987654321"}`,
		"expected owner": `"attributes":{"id":"audit","expected_bucket_owner":"210987654321"}`,
		"bucket":         `"attributes":{"id":"audit","bucket":"other"}`,
		"identity":       `"attributes":{"id":"audit"},"identity":{"bucket":"other"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if r, err := lifecycleReview(t, instance); err == nil {
				t.Fatalf("accepted a conflicting identity: %+v", r)
			}
		})
	}
}

func TestDataGroupOwners(t *testing.T) {
	const prefix = ":us-east-1:" + testAccount + ":"
	for kind, tc := range map[string]struct{ id, arn string }{
		"aws_elasticache_subnet_group":    {"app", "arn:aws:elasticache" + prefix + "subnetgroup:app"},
		"aws_elasticache_parameter_group": {"app", "arn:aws:elasticache" + prefix + "parametergroup:app"},
		"aws_db_option_group":             {"app-mysql", "arn:aws:rds" + prefix + "og:app-mysql"},
		"aws_rds_cluster_endpoint":        {"app-report", "arn:aws:rds" + prefix + "cluster-endpoint:app-report"},
	} {
		t.Run(kind, func(t *testing.T) {
			row := identityRows(kind, tc.id)
			row.Resources[0].Evidence = []string{"caller-account"}
			state := identityState(t, "", kind+` "attributes":{"id":"`+tc.id+`","arn":"`+tc.arn+`"}`)
			empty := identityState(t, "")
			for path, want := range map[string]string{state: "managed", empty: "unmanaged"} {
				r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", row), []string{path}, []string{"1:aws:" + testAccount + ":us-east-1"}, []string{"1:" + kind + ".new=" + tc.id}, "")
				if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != want || r.Findings[0].Block != "" || r.Findings[0].Withheld != "state_matching_only" {
					t.Errorf("want %s without a proposal: %+v, %v", want, r, err)
				}
			}
			// A complete scan lists every object of these types.
			missing := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}
			r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", missing), []string{state}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
			if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "absent" {
				t.Errorf("want absent: %+v, %v", r, err)
			}
		})
	}
}
