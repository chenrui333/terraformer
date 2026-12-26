// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func efsDeniedResponse() (*http.Response, error) {
	resp, err := discoveryXML(http.StatusForbidden, `{"ErrorCode":"AccessDeniedException","Message":"private-response"}`)
	resp.Header.Set("X-Amzn-Errortype", "AccessDeniedException")
	return resp, err
}

func TestInventoryEFSFileSystems(t *testing.T) {
	c := dataScan(t, efsFileSystemResourceType, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Path != "/2015-02-01/file-systems" {
			t.Fatal("unexpected EFS operation")
		}
		switch req.URL.Query().Get("Marker") {
		case "":
			return discoveryXML(200, `{"NextMarker":"next","FileSystems":[
				{"FileSystemId":"fs-11111111","OwnerId":"123456789012","LifeCycleState":"available","CreationToken":"private-response","Name":"private-response","KmsKeyId":"arn:aws:kms:us-east-1:123456789012:key/12345678-abcd-4000-8000-123456789abc"},
				{"FileSystemId":"fs-22222222","LifeCycleState":"available"}]}`)
		case "next":
			return discoveryXML(200, `{"FileSystems":[
				{"FileSystemId":"fs-33333333","OwnerId":"222222222222","LifeCycleState":"available"},
				{"FileSystemId":"fs-44444444","OwnerId":"123456789012","LifeCycleState":"available","FileSystemProtection":{"ReplicationOverwriteProtection":"REPLICATING"}}]}`)
		default:
			t.Fatal("unexpected marker")
			return nil, nil
		}
	})
	if c.Status != inventory.Complete || len(c.Resources) != 4 {
		t.Fatal(c)
	}
	r := c.Resources
	key := inventory.Link{Type: "aws_kms_key", Relation: "encryption-key", ID: "12345678-abcd-4000-8000-123456789abc", Account: "123456789012", Region: "us-east-1"}
	if r[0].Ownership != "account" || !slices.Equal(r[0].Links, []inventory.Link{key}) || r[1].Ownership != "unknown" || r[2].Ownership != "external" || r[2].OwnerAccount != "222222222222" || r[3].Ownership != "unknown" {
		t.Fatal(c)
	}
}

func TestInventoryEFSManagers(t *testing.T) {
	for _, tc := range []struct {
		name, fields, ownership string
		evidence                []string
	}{
		{"not reported", ``, "account", []string{"caller-account"}},
		{"untagged", `,"Tags":[]`, "account", []string{"caller-account", inventory.TagsInspected}},
		{"automatic backups", `,"Tags":[{"Key":"aws:elasticfilesystem:default-backup","Value":"enabled"}]`, "account", []string{"caller-account", inventory.TagsInspected}},
		{"SageMaker domain", `,"Tags":[{"Key":"ManagedByAmazonSageMakerResource","Value":"private-response"}]`, "external", []string{"aws-service-tag"}},
		{"CloudFormation", `,"Tags":[{"Key":"aws:cloudformation:stack-id","Value":"private-response"}]`, "external", []string{"cloudformation-stack-tag"}},
		{"replica", `,"Tags":[],"FileSystemProtection":{"ReplicationOverwriteProtection":"REPLICATING"}`, "unknown", []string{"not-active"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dataScan(t, efsFileSystemResourceType, func(*http.Request) (*http.Response, error) {
				return discoveryXML(200, `{"FileSystems":[{"FileSystemId":"fs-11111111","OwnerId":"123456789012","LifeCycleState":"available"`+tc.fields+`}]}`)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Equal(c.Resources[0].Evidence, tc.evidence) {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryEFSAccessPointPages(t *testing.T) {
	for _, mode := range []string{"denied", "repeat"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := dataScan(t, efsAccessPointResourceType, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Path != "/2015-02-01/access-points" || calls > 2 {
					t.Fatal("unexpected access point read")
				}
				if calls == 1 {
					return discoveryXML(200, `{"AccessPoints":[{"AccessPointId":"fsap-11111111","FileSystemId":"fs-11111111","OwnerId":"123456789012","LifeCycleState":"available","RootDirectory":{"Path":"/private-response"},"ClientToken":"private-response"}],"NextToken":"cursor"}`)
				}
				if req.URL.Query().Get("NextToken") != "cursor" {
					t.Fatal("missing access point continuation")
				}
				if mode == "denied" {
					return efsDeniedResponse()
				}
				return discoveryXML(200, `{"AccessPoints":[],"NextToken":"cursor"}`)
			})
			link := inventory.Link{Relation: "file-system", Type: efsFileSystemResourceType, ID: "fs-11111111", Account: "123456789012"}
			if calls != 2 || c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "fsap-11111111" || !slices.Equal(c.Resources[0].Links, []inventory.Link{link}) {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryEFSMountTargetParents(t *testing.T) {
	calls := 0
	c := dataScan(t, efsMountTargetResourceType, func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path == "/2015-02-01/file-systems" {
			return discoveryXML(200, `{"FileSystems":[
				{"FileSystemId":"fs-11111111","OwnerId":"123456789012"},
				{"FileSystemId":"fs-22222222","OwnerId":"123456789012"},
				{"FileSystemId":"fs-33333333","OwnerId":"222222222222"},
				{"FileSystemId":"fs-44444444"}]}`)
		}
		if req.URL.Path != "/2015-02-01/mount-targets" || calls > 4 {
			t.Fatal("unexpected mount target read")
		}
		switch req.URL.Query().Get("FileSystemId") {
		case "fs-11111111":
			return efsDeniedResponse()
		case "fs-22222222":
			if req.URL.Query().Get("Marker") == "next" {
				return discoveryXML(200, `{"MountTargets":[{"MountTargetId":"fsmt-11111111","OwnerId":"123456789012","FileSystemId":"fs-22222222","SubnetId":"subnet-11111111","VpcId":"vpc-11111111","StatusMessage":"private-response","IpAddress":"private-response"}]}`)
			}
			return discoveryXML(200, `{"NextMarker":"next","MountTargets":[{"MountTargetId":"fsmt-22222222","OwnerId":"123456789012","FileSystemId":"fs-11111111","SubnetId":"subnet-11111111"}]}`)
		default:
			t.Fatal("queried unverified parent")
			return nil, nil
		}
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "fsmt-11111111" {
		t.Fatal(c)
	}
	want := []inventory.Link{
		{Type: efsFileSystemResourceType, Relation: "file-system", ID: "fs-22222222", Account: "123456789012"},
		{Type: "aws_subnet", Relation: "subnet", ID: "subnet-11111111", Inferred: true},
		{Type: "aws_vpc", Relation: "vpc", ID: "vpc-11111111", Inferred: true},
	}
	if !slices.Equal(c.Resources[0].Links, want) {
		t.Fatal(c)
	}
}

func TestInventoryEFSReplicationScope(t *testing.T) {
	const response = `{"Replications":[{"SourceFileSystemId":"fs-11111111","SourceFileSystemArn":"arn:aws:elasticfilesystem:us-east-1:123456789012:file-system/fs-11111111","SourceFileSystemRegion":"us-east-1","Destinations":[{"OwnerId":"222222222222","Region":"us-west-2","FileSystemId":"fs-22222222","Status":"ENABLED","StatusMessage":"private-response","RoleArn":"arn:aws:iam::123456789012:role/private-response/replicator"}]}]}`
	for _, tc := range []struct {
		name, old, replacement string
		status                 string
		resources, links       int
	}{
		{"source", "", "", inventory.Complete, 1, 3},
		{"destination view", "us-east-1", "eu-west-1", inventory.Complete, 0, 0},
		{"wrong partition", "arn:aws:", "arn:aws-cn:", inventory.Incomplete, 0, 0},
		{"wrong source", "file-system/fs-11111111", "file-system/fs-33333333", inventory.Incomplete, 0, 0},
		{"missing destination owner", "222222222222", "", inventory.Incomplete, 1, 1},
		{"foreign partition", "us-west-2", "cn-north-1", inventory.Incomplete, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dataScan(t, efsReplicationConfigurationResourceType, func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/2015-02-01/file-systems/replication-configurations" {
					t.Fatal("unexpected replication read")
				}
				return discoveryXML(200, strings.ReplaceAll(response, tc.old, tc.replacement))
			})
			if c.Status != tc.status || len(c.Resources) != tc.resources {
				t.Fatal(c)
			}
			if tc.resources == 0 {
				return
			}
			r := c.Resources[0]
			if r.ID != "fs-11111111" || len(r.Links) != tc.links || !slices.Contains(r.Links, inventory.Link{Relation: "source", Type: efsFileSystemResourceType, ID: r.ID, Account: "123456789012"}) {
				t.Fatal(c)
			}
			if tc.links == 3 && (!slices.Contains(r.Links, inventory.Link{Relation: "destination", Type: efsFileSystemResourceType, ID: "fs-22222222", Account: "222222222222", Region: "us-west-2"}) || !slices.Contains(r.Links, inventory.Link{Relation: "replication-role", Type: "aws_iam_role", ID: "replicator", Account: "123456789012", Region: "global"})) {
				t.Fatal(c)
			}
		})
	}
}
