// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const inventoryBucketXML = `<Bucket><Name>audit-bucket</Name><BucketRegion>us-east-1</BucketRegion></Bucket>`

func TestInventoryBucketMetadata(t *testing.T) {
	for _, tc := range []struct {
		kind, query, body string
		want              map[string]string
	}{
		{"aws_s3_bucket_versioning", "versioning", `<VersioningConfiguration><Status>Suspended</Status><MfaDelete>Disabled</MfaDelete></VersioningConfiguration>`, map[string]string{"status": "Suspended", "mfa_delete": "Disabled"}},
		{"aws_s3_bucket_ownership_controls", "ownershipControls", `<OwnershipControls><Rule><ObjectOwnership>BucketOwnerEnforced</ObjectOwnership></Rule></OwnershipControls>`, map[string]string{"object_ownership": "BucketOwnerEnforced"}},
		{"aws_s3_bucket_public_access_block", "publicAccessBlock", `<PublicAccessBlockConfiguration><BlockPublicAcls>false</BlockPublicAcls><IgnorePublicAcls>true</IgnorePublicAcls><RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>`, map[string]string{"block_public_acls": "false", "ignore_public_acls": "true", "restrict_public_buckets": "true"}},
		{"aws_s3_bucket_policy", "policyStatus", `<PolicyStatus><IsPublic>false</IsPublic></PolicyStatus>`, map[string]string{"is_public": "false"}},
		{"aws_s3_bucket_lifecycle_configuration", "lifecycle", `<LifecycleConfiguration><Rule><Status>Enabled</Status><Expiration><Date>2027-01-01T00:00:00Z</Date></Expiration></Rule></LifecycleConfiguration>`, map[string]string{"rule_count": "1", "enabled_rule_count": "1", "expiration_rule_count": "1", "transition_storage_classes": inventory.NotSet}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := dataScan(t, tc.kind, func(req *http.Request) (*http.Response, error) {
				q := req.URL.Query()
				if req.Method != http.MethodGet || q.Has("policy") {
					t.Fatal("unexpected request", req.URL)
				}
				if q.Get("bucket-region") == "us-east-1" {
					return s3DiscoveryPage(inventoryBucketXML, "")
				}
				if !q.Has(tc.query) || !strings.HasPrefix(req.URL.Host, "audit-bucket.") || req.Header.Get("X-Amz-Expected-Bucket-Owner") != "123456789012" {
					t.Fatal("unscoped or unselected detail read", req.URL)
				}
				return discoveryXML(200, tc.body)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.ID != "audit-bucket" || r.Ownership != "unknown" || !maps.Equal(r.Config, tc.want) || !slices.Contains(r.Links, inventory.Link{Type: "aws_s3_bucket", Relation: "bucket", ID: r.ID}) {
				t.Fatal(r)
			}
			spec, _ := inventory.Lookup(tc.kind)
			if spec.ImportByID || spec.StateID == nil || !spec.StateID.MatchString(r.ID) {
				t.Fatalf("unsafe state or adoption classification: %+v", spec)
			}
		})
	}
}

func TestInventoryBucketLifecycleFields(t *testing.T) {
	const kind = "aws_s3_bucket_lifecycle_configuration"
	const secret = `<ID>private-response</ID><Filter><And><Prefix>private-response/</Prefix><Tag><Key>private-response</Key><Value>private-response</Value></Tag></And></Filter>`
	rule := func(status, actions string) string {
		return "<Rule>" + secret + "<Status>" + status + "</Status>" + actions + "</Rule>"
	}
	const expire = `<Expiration><Days>30</Days></Expiration>`
	const noncurrent = `<NoncurrentVersionExpiration><NoncurrentDays>7</NoncurrentDays></NoncurrentVersionExpiration>`
	const abort = `<AbortIncompleteMultipartUpload><DaysAfterInitiation>3</DaysAfterInitiation></AbortIncompleteMultipartUpload>`
	type fields = map[string]string
	const classes, size = "transition_storage_classes", "transition_default_minimum_object_size"
	// Each body starts with the minimum size, which S3 returns as a header.
	checkFieldRows(t, kind, []fieldRow{
		{"varies_by_storage_class " + rule("Enabled", expire+`<Transition><Days>10</Days><StorageClass>GLACIER</StorageClass></Transition>`) +
			rule("Enabled", noncurrent+`<NoncurrentVersionTransition><NoncurrentDays>1</NoncurrentDays><StorageClass>DEEP_ARCHIVE</StorageClass></NoncurrentVersionTransition>`) + rule("Enabled", abort),
			fields{"rule_count": "3", "enabled_rule_count": "3", "expiration_rule_count": "2", classes: "DEEP_ARCHIVE,GLACIER", size: "varies_by_storage_class"}},
		// A disabled rule keeps its actions but does not apply them.
		{"all_storage_classes_128K " + rule("Enabled", `<Expiration><ExpiredObjectDeleteMarker>true</ExpiredObjectDeleteMarker></Expiration>`) +
			rule("Disabled", expire+`<Transition><Days>10</Days><StorageClass>GLACIER</StorageClass></Transition>`),
			fields{"rule_count": "2", "enabled_rule_count": "1", "expiration_rule_count": "1", classes: inventory.NotSet, size: "all_storage_classes_128K"}},
		{" " + rule("Enabled", `<Expiration><ExpiredObjectDeleteMarker>false</ExpiredObjectDeleteMarker></Expiration><Transition><Days>10</Days></Transition>`),
			fields{"expiration_rule_count": "0", classes: "", size: ""}},
	}, func(body string) inventory.Collection {
		size, rules, _ := strings.Cut(body, " ")
		return dataScan(t, kind, func(req *http.Request) (*http.Response, error) {
			q := req.URL.Query()
			if q.Get("bucket-region") == "us-east-1" {
				return s3DiscoveryPage(inventoryBucketXML, "")
			}
			if !q.Has("lifecycle") || !strings.HasPrefix(req.URL.Host, "audit-bucket.") || req.Header.Get("X-Amz-Expected-Bucket-Owner") != "123456789012" {
				t.Fatal("unscoped or unselected detail read", req.URL)
			}
			res, err := discoveryXML(200, "<LifecycleConfiguration>"+rules+"</LifecycleConfiguration>")
			if size != "" {
				res.Header.Set("X-Amz-Transition-Default-Minimum-Object-Size", size)
			}
			return res, err
		})
	})
}

func TestInventoryBucketMetadataAbsence(t *testing.T) {
	for _, tc := range []struct {
		kind, body, status string
		code               int
	}{
		{"aws_s3_bucket_versioning", `<VersioningConfiguration/>`, inventory.Complete, 200},
		{"aws_s3_bucket_ownership_controls", `<Error><Code>OwnershipControlsNotFoundError</Code></Error>`, inventory.Complete, 404},
		{"aws_s3_bucket_public_access_block", `<Error><Code>NoSuchPublicAccessBlockConfiguration</Code></Error>`, inventory.Complete, 404},
		{"aws_s3_bucket_policy", `<Error><Code>NoSuchBucketPolicy</Code></Error>`, inventory.Complete, 404},
		{"aws_s3_bucket_lifecycle_configuration", `<Error><Code>NoSuchLifecycleConfiguration</Code></Error>`, inventory.Complete, 404},
		{"aws_s3_bucket_lifecycle_configuration", `<Error><Code>NoSuchBucket</Code></Error>`, inventory.Incomplete, 404},
		{"aws_s3_bucket_lifecycle_configuration", `<Error><Code>AccessDenied</Code><Message>private-response</Message></Error>`, inventory.Incomplete, 403},
		{"aws_s3_bucket_lifecycle_configuration", `<LifecycleConfiguration/>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_lifecycle_configuration", `<LifecycleConfiguration><Rule><Status>Enabled</Status></Rule><Rule><Status>private-response</Status></Rule></LifecycleConfiguration>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_policy", `<Error><Code>NoSuchBucket</Code></Error>`, inventory.Incomplete, 404},
		{"aws_s3_bucket_policy", `<PolicyStatus/>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_public_access_block", `<PublicAccessBlockConfiguration/>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_ownership_controls", `<OwnershipControls><Rule><ObjectOwnership>private-response</ObjectOwnership></Rule></OwnershipControls>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_versioning", `<VersioningConfiguration><Status>private-response</Status></VersioningConfiguration>`, inventory.Incomplete, 200},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := dataScan(t, tc.kind, func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Has("bucket-region") {
					return s3DiscoveryPage(inventoryBucketXML, "")
				}
				return discoveryXML(tc.code, tc.body)
			})
			if c.Status != tc.status || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryBucketPolicyCoverage(t *testing.T) {
	const denied = `<Error><Code>AccessDenied</Code><Message>private-response</Message></Error>`
	c := dataScan(t, "aws_s3_bucket_policy", func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("bucket-region") != "us-east-1" || req.URL.Query().Has("policyStatus") {
			t.Fatalf("expected only a regional bucket list before denial, got %s", req.URL)
		}
		return discoveryXML(403, denied)
	})
	if c.Status != inventory.Denied || c.Permission != "s3:ListAllMyBuckets" {
		t.Fatal(c)
	}
	c = dataScan(t, "aws_s3_bucket_policy", func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		switch {
		case q.Get("bucket-region") == "us-east-1" && q.Get("continuation-token") == "next":
			return s3DiscoveryPage(inventoryBucketXML, "")
		case q.Get("bucket-region") == "us-east-1":
			return s3DiscoveryPage(`<Bucket><Name>other-region</Name><BucketRegion>eu-west-1</BucketRegion></Bucket><Bucket><Name>denied-bucket</Name><BucketRegion>us-east-1</BucketRegion></Bucket>`, "next")
		case q.Has("policyStatus") && strings.HasPrefix(req.URL.Host, "denied-bucket."):
			return discoveryXML(403, denied)
		case q.Has("policyStatus") && strings.HasPrefix(req.URL.Host, "audit-bucket."):
			return discoveryXML(200, `<PolicyStatus><IsPublic>true</IsPublic></PolicyStatus>`)
		default:
			t.Fatalf("out-of-scope read: %s", req.URL)
			return nil, nil
		}
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "audit-bucket" || c.Resources[0].Config["is_public"] != "true" {
		t.Fatal(c)
	}
}
