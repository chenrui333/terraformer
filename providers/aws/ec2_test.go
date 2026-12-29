// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

type instancePages struct {
	pages           int
	missingID       bool
	selected, reads []string
	tags            map[string][]string
	err             error
}

func (p *instancePages) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	p.pages++
	for _, f := range in.Filters {
		if aws.ToString(f.Name) == "instance-id" {
			p.selected = f.Values
		}
		if name := aws.ToString(f.Name); strings.HasPrefix(name, "tag") {
			p.tags = map[string][]string{name: f.Values}
		}
	}
	id := "i-1"
	out := &ec2.DescribeInstancesOutput{}
	if in.NextToken == nil {
		out.NextToken = aws.String("next")
	} else {
		id = "i-2"
	}
	tag := types.Tag{Key: aws.String("env"), Value: aws.String("a")}
	if id == "i-2" {
		tag = types.Tag{Key: aws.String("environment"), Value: aws.String("a*")}
	}
	out.Reservations = []types.Reservation{{Instances: []types.Instance{{InstanceId: &id, Tags: []types.Tag{tag}}}}}
	if p.missingID {
		out.Reservations[0].Instances[0].InstanceId = nil
	}
	return out, nil
}

func (p *instancePages) DescribeInstanceAttribute(_ context.Context, in *ec2.DescribeInstanceAttributeInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceAttributeOutput, error) {
	p.reads = append(p.reads, aws.ToString(in.InstanceId))
	return &ec2.DescribeInstanceAttributeOutput{}, p.err
}

func TestEC2UnreadInterfaces(t *testing.T) {
	kind := func(name string) types.InstanceNetworkInterface {
		return types.InstanceNetworkInterface{InterfaceType: &name}
	}
	for want, interfaces := range map[string][]types.InstanceNetworkInterface{
		"": {kind("interface")},
		"the configuration does not show an Elastic Fabric Adapter; a replacement would not have them":                                     {kind("efa")},
		"the configuration does not show 2 additional network interfaces; a replacement would not have them":                               {kind("interface"), kind("interface"), kind("trunk")},
		"the configuration does not show an Elastic Fabric Adapter and 1 additional network interfaces; a replacement would not have them": {kind("interface"), kind("efa-only")},
	} {
		if got := unreadInterfaces(&types.Instance{NetworkInterfaces: interfaces}); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestEC2InstanceEnrichment(t *testing.T) {
	var g Ec2Generator
	if err := g.ParseFilters([]string{"aws_instance=i-1:i-2", "Name=id;Value=i-2", "vpc=vpc-1"}); err != nil {
		t.Fatal(err)
	}
	p := &instancePages{}
	if err := g.loadInstances(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if p.pages != 2 || !slices.Equal(p.selected, []string{"i-2"}) || !slices.Equal(p.reads, p.selected) || len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "i-2" {
		t.Fatalf("unexpected instance selection: %+v", p)
	}
	g.Filter[0].AcceptableValues = []string{"i-1"}
	p = &instancePages{}
	if err := g.loadInstances(t.Context(), p); err != nil || p.pages != 0 {
		t.Fatalf("disjoint filters made %d requests: %v", p.pages, err)
	}
	g.Filter = g.Filter[:1]
	for i := 3; i <= 202; i++ {
		g.Filter[0].AcceptableValues = append(g.Filter[0].AcceptableValues, fmt.Sprintf("i-%d", i))
	}
	if err := g.loadInstances(t.Context(), p); err != nil || p.selected != nil || !slices.Equal(p.reads, []string{"i-1"}) {
		t.Fatalf("oversized filter: %+v, %v", p, err)
	}
	g.Filter[0].AcceptableValues = g.Filter[0].AcceptableValues[:200]
	p = &instancePages{}
	if err := g.loadInstances(t.Context(), p); err != nil || len(p.selected) != 200 || !slices.Equal(p.reads, []string{"i-1"}) {
		t.Fatalf("200-value filter: %+v, %v", p, err)
	}
	g = Ec2Generator{}
	p = &instancePages{missingID: true}
	if err := g.loadInstances(t.Context(), p); err == nil || len(g.Resources) != 0 || len(p.reads) != 0 {
		t.Fatalf("missing ID: %+v, %v", p, err)
	}
	p = &instancePages{err: errors.New("access denied")}
	if err := g.loadInstances(t.Context(), p); !errors.Is(err, p.err) || len(g.Resources) != 0 {
		t.Fatalf("unexpected enrichment success: %v", err)
	}
}

// EC2 leaves out most instances without the tag, but it reads * and ? in a
// filter as wildcards. Terraformer does not, so discovery must not read the
// user data of an instance that only a wildcard matches.
func TestEC2ReadsUserDataOnlyOfInstancesWithTheTag(t *testing.T) {
	for _, tc := range []struct {
		filter      string
		tags        map[string][]string
		reads, note string
	}{
		{"Name=tags.env", map[string][]string{"tag-key": {"env"}}, "i-1", ""},
		{"Name=tags.env*", map[string][]string{"tag-key": {"env*"}}, "", "wildcard key"},
		{"Type=aws_instance;Name=tags.env;Value=a:b", map[string][]string{"tag:env": {"a", "b"}}, "i-1", ""},
		{"Name=tags.env;Value=?", map[string][]string{"tag:env": {"?"}}, "", "wildcard value"},
		{"Name=tags.environment;Value=a*", map[string][]string{"tag:environment": {"a*"}}, "i-2", "a value with a star"},
		{"Type=ebs_volume;Name=tags.env;Value=a", nil, "i-1 i-2", ""},
	} {
		var g Ec2Generator
		g.SetProviderName("aws")
		if err := g.ParseFilters([]string{tc.filter}); err != nil {
			t.Fatal(err)
		}
		p := &instancePages{}
		if err := g.loadInstances(t.Context(), p); err != nil || !reflect.DeepEqual(p.tags, tc.tags) {
			t.Errorf("%s: EC2 gets the tags %v, want %v; %v", tc.filter, p.tags, tc.tags, err)
		}
		if got := strings.Join(p.reads, " "); got != tc.reads || len(g.Resources) != len(p.reads) {
			t.Errorf("%s: reads the user data of %q, want %q (%s); %d resources", tc.filter, got, tc.reads, tc.note, len(g.Resources))
		}
	}
}
