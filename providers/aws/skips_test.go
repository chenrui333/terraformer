// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Reports name full Terraform types, whatever name the caller uses.
func TestUnreadyObjectsHaveFullTypes(t *testing.T) {
	s, skips := &AWSService{}, &importreport.Skips{}
	s.CollectSkips(skips)
	s.countUnready(false, "sample_thing", "a", importreport.ReasonDeleted)
	s.countUnready(false, "aws_sample_thing", "b", importreport.ReasonDeleted)
	s.countUnready(false, "aws_sample_thing", "", importreport.ReasonDeleted)
	s.countUnready(true, "aws_sample_thing", "c", importreport.ReasonDeleted)
	checkSkips(t, skips, importreport.Skip{Reason: importreport.ReasonDeleted, Type: "aws_sample_thing", Objects: 2})
}

// The order of the sightings of an object must not decide whether a report
// hides something.
func TestSettleSkips(t *testing.T) {
	const kind, other = "aws_sample_thing", "aws_other_thing"
	const pending, gone, foreign, secret = importreport.ReasonNotReady, importreport.ReasonDeleted, importreport.ReasonOwnership, importreport.ReasonCredential
	const ready = importreport.Reason("")
	type reasons = []importreport.Reason
	for _, tc := range []struct {
		sightings reasons
		want      reasons // that the report shows
	}{
		{reasons{ready}, nil},
		{reasons{ready, ready}, nil},
		{reasons{pending, ready}, nil},
		{reasons{ready, pending}, nil},
		{reasons{pending, ready, pending}, nil},
		{reasons{pending, pending}, reasons{pending}},
		{reasons{ready, gone}, reasons{gone}},
		{reasons{gone, ready}, reasons{gone}},
		{reasons{ready, gone, ready, gone}, reasons{gone}},
		{reasons{ready, gone, pending}, reasons{gone}},
		{reasons{pending, gone}, reasons{gone}},
		{reasons{gone, pending}, reasons{pending}},
		{reasons{foreign, foreign}, reasons{foreign}},
		{reasons{foreign, ready}, reasons{foreign}},
		{reasons{ready, foreign}, reasons{foreign}},
		{reasons{secret, ready}, reasons{secret}},
		{reasons{pending, secret}, reasons{secret}},
		{reasons{secret, pending}, reasons{secret}},
		{reasons{secret, gone, ready}, reasons{secret, gone}},
	} {
		for _, named := range []bool{false, true} {
			for _, refuse := range []bool{false, true} {
				g, got, want := &AWSService{}, &importreport.Skips{}, &importreport.Skips{}
				g.SetProviderName("aws")
				g.CollectSkips(got)
				if named {
					if err := g.ParseFilters([]string{"sample_thing=a"}); err != nil {
						t.Fatal(err)
					}
				}
				imported := 0
				err := g.settleSkips(func() error {
					// The same ID can name an object of another type.
					g.CountSkipped(pending, other, "a")
					for _, reason := range tc.sightings {
						switch {
						case reason == ready:
							imported = 1
							g.Resources = append(g.Resources, terraformutils.NewSimpleResource("a", "a", kind, "aws", nil))
						case refuse && stateReason(reason):
							if err := g.skipResource(reason, kind, "a", "detail"); err != nil {
								t.Errorf("%q: refused before the end: %v", tc.sightings, err)
							}
						default:
							g.CountSkipped(reason, kind, "a")
						}
					}
					if len(got.All()) != 0 {
						t.Errorf("%q: counted %+v before the end", tc.sightings, got.All())
					}
					return nil
				})
				want.Add(importreport.Skip{Reason: pending, Type: other, Objects: 1})
				refusal := importreport.Reason("")
				for _, reason := range tc.want {
					if named && refuse && stateReason(reason) {
						refusal = reason
						continue
					}
					want.Add(importreport.Skip{Reason: reason, Type: kind, Objects: 1, Requested: named})
				}
				// Another reason does not answer a request that was refused.
				if named && refuse && imported == 0 && refusal == "" && slices.ContainsFunc(tc.sightings, stateReason) {
					refusal = pending
				}
				if refused := importreport.ReasonFor(err, ""); refused != refusal || (err != nil) != (refusal != "") {
					t.Errorf("%q, named %t: error = %v, want %q", tc.sightings, named, err, refusal)
				}
				if len(g.Resources) != imported {
					t.Errorf("%q: imported %d, want %d", tc.sightings, len(g.Resources), imported)
				}
				if !slices.Equal(got.All(), want.All()) {
					t.Errorf("%q, named %t, refuse %t: counted %+v, want %+v", tc.sightings, named, refuse, got.All(), want.All())
				}
			}
		}
	}
}

// An error of the discovery must not lose what it left out, and counting works
// outside of it, too.
func TestSettleSkipsAfterAnError(t *testing.T) {
	g, skips, failure := &AWSService{}, &importreport.Skips{}, errors.New("page 2")
	g.CollectSkips(skips)
	if err := g.settleSkips(func() error {
		g.CountSkipped(importreport.ReasonNotReady, "aws_sample_thing", "a")
		return failure
	}); !errors.Is(err, failure) {
		t.Errorf("error = %v, want %v", err, failure)
	}
	g.CountSkipped(importreport.ReasonNotReady, "aws_sample_thing", "a")
	checkSkips(t, skips, importreport.Skip{Reason: importreport.ReasonNotReady, Type: "aws_sample_thing", Objects: 2})
}

type skippingDiscovery struct {
	AWSService
	err error
}

func (g *skippingDiscovery) InitResources() error {
	return errors.Join(g.skipResource(importreport.ReasonNotReady, "sample_thing", "a", "not yet"), g.err)
}

// The error says why the discovery is incomplete. The refusal could be out of
// date, but must not get lost.
func TestRefusalWithAnError(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "AccessDenied", Message: "page 2"}
	for _, tc := range []struct {
		err, want error
	}{
		{nil, nil},
		{denied, denied},
		{&smithy.GenericAPIError{Code: "InvalidAction", Message: "Unavailable Operation"}, nil},
	} {
		output := captureDiscoveryLog(t)
		g := &AwsFacade{service: &skippingDiscovery{err: tc.err}}
		g.CollectSkips(&importreport.Skips{})
		if err := g.ParseFilters([]string{"sample_thing=a"}); err != nil {
			t.Fatal(err)
		}
		err := g.InitResources()
		refused := err != nil && importreport.ReasonFor(err, "") == importreport.ReasonNotReady
		if tc.want != nil && (!errors.Is(err, tc.want) || refused || !strings.Contains(output.String(), `aws_sample_thing "a"`)) {
			t.Errorf("error = %v, log = %q, want %v and the refusal in the log", err, output, tc.want)
		}
		if tc.want == nil && !refused {
			t.Errorf("after %v: error = %v, want the refusal", tc.err, err)
		}
	}
}

// Different objects can share an ID that is unique only below a parent.
func TestRepeatedResources(t *testing.T) {
	grant := func(function, importID string) terraformutils.Resource {
		r := terraformutils.NewResource("sid", "sid", "aws_lambda_permission", "aws", map[string]string{"function_name": function}, nil, nil)
		r.InstanceState.Meta = map[string]any{"import_id": importID}
		return r
	}
	g := &AWSService{}
	if err := g.settleSkips(func() error {
		g.Resources = []terraformutils.Resource{grant("one", "one/sid"), grant("two", "two/sid"), grant("one", "one/sid"), grant("one", "other/sid")}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range g.Resources {
		got = append(got, r.InstanceState.Meta["import_id"].(string))
	}
	if want := []string{"one/sid", "two/sid", "other/sid"}; !slices.Equal(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

// A participant of a shared VPC sees what only the owner can manage.
func TestSharedNetworksAreNotSilent(t *testing.T) {
	const account, other = "111111111111", "222222222222"
	owners := []string{account, other}
	want := func(kind string) []importreport.Skip {
		return []importreport.Skip{{Reason: importreport.ReasonOwnership, Type: kind, Objects: 1}}
	}
	check := func(kind string, collect func(*importreport.Skips) int) {
		skips := &importreport.Skips{}
		if n := collect(skips); n != 1 || !slices.Equal(skips.All(), want(kind)) {
			t.Errorf("%s: %d resources, counted %v", kind, n, skips.All())
		}
	}
	check("aws_subnet", func(skips *importreport.Skips) int {
		out := &ec2.DescribeSubnetsOutput{}
		for _, owner := range owners {
			out.Subnets = append(out.Subnets, types.Subnet{SubnetId: aws.String("subnet-" + owner), OwnerId: &owner})
		}
		g := SubnetGenerator{}
		g.CollectSkips(skips)
		return len(g.createResources(out, account))
	})
	check("aws_network_acl", func(skips *importreport.Skips) int {
		out := &ec2.DescribeNetworkAclsOutput{}
		for _, owner := range owners {
			out.NetworkAcls = append(out.NetworkAcls, types.NetworkAcl{NetworkAclId: aws.String("acl-" + owner), OwnerId: &owner})
		}
		g := NaclGenerator{}
		g.CollectSkips(skips)
		return len(g.createResources(out, account))
	})
	check("aws_internet_gateway", func(skips *importreport.Skips) int {
		out := &ec2.DescribeInternetGatewaysOutput{}
		for _, owner := range owners {
			out.InternetGateways = append(out.InternetGateways, types.InternetGateway{InternetGatewayId: aws.String("igw-" + owner), OwnerId: &owner})
		}
		g := &IgwGenerator{}
		g.CollectSkips(skips)
		return len(g.createResources(out, account))
	})
}
