// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/smithy-go"
)

// The inventory relies on these properties of the SDK's XML decoder: a cut off
// response fails, a missing list is nil, and an empty list is not nil.
func TestAWSResponseDecoding(t *testing.T) {
	type list struct {
		missing bool
		ids     []string
	}
	ctx := t.Context()
	for _, tc := range []struct {
		name, prefix, list, item, suffix, tail, failure string
		read                                            func(aws.Config) (list, error)
	}{
		{
			name: "ec2", prefix: `<?xml version="1.0" encoding="UTF-8"?><DescribeVpcsResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/">`,
			list: "vpcSet", item: "<item><isDefault>false</isDefault><vpcId>%s</vpcId></item>", suffix: "</DescribeVpcsResponse>",
			failure: `<Response><Errors><Error><Code>Denied.Test</Code><Message>no</Message></Error></Errors><RequestID>r</RequestID></Response>`,
			read: func(cfg aws.Config) (list, error) {
				out, err := ec2.NewFromConfig(cfg).DescribeVpcs(ctx, &ec2.DescribeVpcsInput{})
				if err != nil {
					return list{}, err
				}
				l := list{missing: out.Vpcs == nil}
				for _, v := range out.Vpcs {
					l.ids = append(l.ids, aws.ToString(v.VpcId))
				}
				return l, nil
			},
		},
		{
			name: "rds", prefix: `<DescribeDBInstancesResponse xmlns="http://rds.amazonaws.com/doc/2014-10-31/"><DescribeDBInstancesResult>`,
			list: "DBInstances", item: "<DBInstance><DBInstanceIdentifier>%s</DBInstanceIdentifier></DBInstance>", suffix: "</DescribeDBInstancesResult>", tail: "</DescribeDBInstancesResponse>",
			failure: `<ErrorResponse><Error><Type>Sender</Type><Code>Denied.Test</Code><Message>no</Message></Error></ErrorResponse>`,
			read: func(cfg aws.Config) (list, error) {
				out, err := rds.NewFromConfig(cfg).DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{})
				if err != nil {
					return list{}, err
				}
				l := list{missing: out.DBInstances == nil}
				for _, v := range out.DBInstances {
					l.ids = append(l.ids, aws.ToString(v.DBInstanceIdentifier))
				}
				return l, nil
			},
		},
		{
			name: "iam", prefix: `<ListRoleTagsResponse><ListRoleTagsResult><IsTruncated>false</IsTruncated>`,
			list: "Tags", item: "<member><Key>%s</Key><Value/></member>", suffix: "</ListRoleTagsResult>", tail: "</ListRoleTagsResponse>",
			failure: `<ErrorResponse><Error><Code>Denied.Test</Code><Message>no</Message></Error></ErrorResponse>`,
			read: func(cfg aws.Config) (list, error) {
				out, err := iam.NewFromConfig(cfg).ListRoleTags(ctx, &iam.ListRoleTagsInput{RoleName: aws.String("role")})
				if err != nil {
					return list{}, err
				}
				l := list{missing: out.Tags == nil}
				for _, v := range out.Tags {
					if v.Value == nil {
						return l, errors.New("an empty value was read as a missing one")
					}
					l.ids = append(l.ids, aws.ToString(v.Key))
				}
				return l, nil
			},
		},
		{
			name: "s3", prefix: `<ListAllMyBucketsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Owner><ID>o</ID></Owner>`,
			list: "Buckets", item: "<Bucket><Name>%s</Name></Bucket>", suffix: "</ListAllMyBucketsResult>",
			failure: `<Error><Code>Denied.Test</Code><Message>no</Message></Error>`,
			read: func(cfg aws.Config) (list, error) {
				out, err := s3.NewFromConfig(cfg).ListBuckets(ctx, &s3.ListBucketsInput{})
				if err != nil {
					return list{}, err
				}
				l := list{missing: out.Buckets == nil}
				for _, v := range out.Buckets {
					l.ids = append(l.ids, aws.ToString(v.Name))
				}
				return l, nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(status int, body string) (list, error) {
				return tc.read(inventoryConfig(func(*http.Request) (*http.Response, error) { return discoveryXML(status, body) }))
			}
			items := func(ids ...string) string {
				s := "<" + tc.list + ">"
				for _, id := range ids {
					s += "\n  " + fmt.Sprintf(tc.item, id)
				}
				return s + "\n</" + tc.list + ">"
			}
			for name, c := range map[string]struct {
				body string
				want list
			}{
				"missing":      {"", list{missing: true}},
				"self-closing": {"<" + tc.list + "/>", list{}},
				"empty":        {items(), list{}},
				"unknown":      {"<new><" + tc.list + "/></new><!-- c -->" + items("a", "b") + "<new a='1'/>", list{ids: []string{"a", "b"}}},
				"escaped":      {items("a&amp;&#x2d;<![CDATA[<b>]]>", "é"), list{ids: []string{"a&-<b>", "é"}}},
			} {
				got, err := read(200, tc.prefix+c.body+tc.suffix+tc.tail)
				if err != nil || fmt.Sprint(got) != fmt.Sprint(c.want) {
					t.Errorf("%s: got %v and %v, want %v", name, got, err, c.want)
				}
			}
			body := tc.prefix + items("a", "b") + tc.suffix
			for n := 1; n < len(body); n++ {
				if got, err := read(200, body[:n]); err == nil {
					t.Fatalf("read %v from a response cut off after %q", got, body[:n])
				}
			}
			var failure smithy.APIError
			if _, err := read(403, tc.failure); !errors.As(err, &failure) || failure.ErrorCode() != "Denied.Test" {
				t.Errorf("wrong error: %v", err)
			}
		})
	}
}

// An attribute without a value must not read as an empty attribute.
func TestAWSMapEntryDecoding(t *testing.T) {
	read := func(entry string) (map[string]string, error) {
		cfg := inventoryConfig(func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, `<GetTopicAttributesResponse><GetTopicAttributesResult><Attributes><entry>`+entry+`</entry><entry><key>z</key><value>1</value></entry></Attributes></GetTopicAttributesResult></GetTopicAttributesResponse>`)
		})
		out, err := sns.NewFromConfig(cfg).GetTopicAttributes(t.Context(), &sns.GetTopicAttributesInput{TopicArn: aws.String("arn:aws:sns:us-east-1:123456789012:t")})
		if err != nil {
			return nil, err
		}
		return out.Attributes, nil
	}
	got, err := read("<key>Policy</key><value/>")
	if err != nil || fmt.Sprint(got) != "map[Policy: z:1]" {
		t.Errorf("got %v and %v", got, err)
	}
	for _, entry := range []string{"<key>Policy</key>", "<value>v</value>", ""} {
		if got, err := read(entry); err == nil {
			t.Errorf("%q: got %v, want an error", entry, got)
		}
	}
}
