// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// Three objects without tags, so that only a stack can show their manager.
var untagged = map[string]struct{ action, body string }{
	"aws_vpc_endpoint":     {"DescribeVpcEndpoints", `<vpcEndpointSet><item><vpcEndpointId>vpce-12345678</vpcEndpointId><state>available</state><requesterManaged>false</requesterManaged><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><tagSet/></item></vpcEndpointSet>`},
	"aws_internet_gateway": {"DescribeInternetGateways", `<internetGatewaySet><item><internetGatewayId>igw-12345678</internetGatewayId><ownerId>123456789012</ownerId><attachmentSet/><tagSet/></item></internetGatewaySet>`},
	"aws_subnet":           {"DescribeSubnets", `<subnetSet><item><subnetId>subnet-12345678</subnetId><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><defaultForAz>false</defaultForAz><tagSet/></item></subnetSet>`},
}

var untaggedKinds = []string{"aws_vpc_endpoint", "aws_internet_gateway", "aws_subnet"}

// scanManagers inspects the three objects in one scan. It returns them by type
// and the number of requests by action.
func scanManagers(t *testing.T, stacks func(action string, r *http.Request) (*http.Response, error)) (map[string]inventory.Collection, map[string]int) {
	t.Helper()
	requests := map[string]int{}
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		action := tagRequest(t, r)
		requests[action]++
		for _, object := range untagged {
			if action == object.action {
				return discoveryXML(200, "<"+action+"Response>"+object.body+"</"+action+"Response>")
			}
		}
		return stacks(action, r)
	})
	cfg.Retryer = func() aws.Retryer {
		return retry.NewStandard(func(o *retry.StandardOptions) {
			o.Backoff = retry.BackoffDelayerFunc(func(int, error) (time.Duration, error) { return 0, nil })
		})
	}
	s, err := scanInventoryVersion(t.Context(), cfg, cfg.Region, untaggedKinds, inventory.Version, inventoryManagers())
	if err != nil {
		t.Fatal(err)
	}
	collections := map[string]inventory.Collection{}
	for _, c := range s.Collections {
		if len(c.Resources) != 1 {
			t.Fatalf("lost an object: %+v", c)
		}
		collections[c.Type] = c
	}
	return collections, requests
}

func independent(c inventory.Collection) bool {
	return slices.Contains(c.Resources[0].Evidence, inventory.StacksInspected)
}

// A stack can create an object after the scan began. The stacks must be read
// after every list, or an object of a later list looks independent.
func TestManagersReadAfterObjects(t *testing.T) {
	created := false
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		action := tagRequest(t, r)
		switch action {
		case "DescribeVpcEndpoints", "DescribeSubnets":
			body := untagged["aws_vpc_endpoint"].body
			if action == "DescribeSubnets" {
				body, created = untagged["aws_subnet"].body, true // Just before this list.
			}
			return discoveryXML(200, "<"+action+"Response>"+body+"</"+action+"Response>")
		}
		members := ""
		if created {
			members = stackMember("AWS::EC2::Subnet", "subnet-12345678", "CREATE_COMPLETE")
		}
		return discoveryXML(200, stackAnswers(members)[action])
	})
	s, err := scanInventoryVersion(t.Context(), cfg, cfg.Region, []string{"aws_vpc_endpoint", "aws_subnet"}, inventory.Version, inventoryManagers())
	if err != nil || len(s.Collections) != 2 {
		t.Fatalf("%+v, %v", s, err)
	}
	for _, c := range s.Collections {
		if want := map[string]string{"aws_vpc_endpoint": "account", "aws_subnet": "external"}[c.Type]; c.Resources[0].Ownership != want {
			t.Errorf("%s is %s, not %s", c.Type, c.Resources[0].Ownership, want)
		}
	}
}

// stackPages answers for a region with many stacks, 100 on each page. Every
// tenth stack has a second page of resources, and the last one has the subnet.
func stackPages(stacks int) func(string, *http.Request) (*http.Response, error) {
	const prefix = "arn:aws:cloudformation:us-east-1:123456789012:stack/"
	return func(action string, r *http.Request) (*http.Response, error) {
		var body strings.Builder
		next := ""
		switch action {
		case "ListStacks":
			first, _ := strconv.Atoi(r.Form.Get("NextToken"))
			for n := first; n < min(first+100, stacks); n++ {
				parent, name := "", "app"
				switch n % 3 {
				case 1: // Nested in the previous one.
					parent = fmt.Sprintf("<ParentId>%sapp-%d/x</ParentId>", prefix, n-1)
				case 2:
					name = "StackSet-baseline"
				}
				fmt.Fprintf(&body, "<member><StackId>%s%s-%d/x</StackId>%s<StackStatus>UPDATE_COMPLETE</StackStatus></member>", prefix, name, n, parent)
			}
			if first+100 < stacks {
				next = strconv.Itoa(first + 100)
			}
			return discoveryXML(200, "<ListStacksResponse><ListStacksResult><StackSummaries>"+body.String()+"</StackSummaries><NextToken>"+next+"</NextToken></ListStacksResult></ListStacksResponse>")
		case "ListStackResources":
			name := strings.TrimSuffix(strings.TrimPrefix(r.Form.Get("StackName"), prefix), "/x")
			n, err := strconv.Atoi(name[strings.LastIndexByte(name, '-')+1:])
			if err != nil {
				return nil, err
			}
			body.WriteString(stackMember("AWS::SQS::Queue", "queue-"+name+r.Form.Get("NextToken"), "CREATE_COMPLETE"))
			if n%10 == 9 && r.Form.Get("NextToken") == "" {
				next = "more"
			} else if n == stacks-1 {
				body.WriteString(stackMember("AWS::EC2::Subnet", "subnet-12345678", "CREATE_COMPLETE"))
			}
			return discoveryXML(200, "<ListStackResourcesResponse><ListStackResourcesResult><StackResourceSummaries>"+body.String()+"</StackResourceSummaries><NextToken>"+next+"</NextToken></ListStackResourcesResult></ListStackResourcesResponse>")
		}
		return nil, fmt.Errorf("unexpected request %q", action)
	}
}

// The cost depends on the stacks, not on the selected types or objects.
func TestManagersRequests(t *testing.T) {
	for _, stacks := range []int{50, 500, 2000} {
		c, requests := scanManagers(t, stackPages(stacks))
		if got, want := requests["ListStacks"], (stacks+99)/100; got != want {
			t.Errorf("%d stacks: %d ListStacks requests, not %d", stacks, got, want)
		}
		if got, want := requests["ListStackResources"], stacks+stacks/10; got != want {
			t.Errorf("%d stacks: %d ListStackResources requests, not %d", stacks, got, want)
		}
		if c["aws_subnet"].Resources[0].Ownership != "external" || !independent(c["aws_vpc_endpoint"]) || !independent(c["aws_internet_gateway"]) {
			t.Errorf("%d stacks: %+v", stacks, c)
		}
	}
}

// One failure is enough to know that no collection gets the proof.
func TestManagersFailOnce(t *testing.T) {
	answer := stackPages(500)
	for last, pages := range map[int]int{1: 1, 300: 3} {
		read := 0
		c, requests := scanManagers(t, func(action string, r *http.Request) (*http.Response, error) {
			if action == "ListStackResources" {
				if read++; read >= last {
					return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>no</Message></Error></ErrorResponse>`)
				}
			}
			return answer(action, r)
		})
		if requests["ListStackResources"] != last || requests["ListStacks"] != pages {
			t.Errorf("repeated a failed inspection: %v", requests)
		}
		for kind, c := range c {
			if c.Status != inventory.Incomplete || independent(c) {
				t.Errorf("%s: %+v", kind, c)
			}
		}
	}
}

func TestManagersThrottled(t *testing.T) {
	answer, throttled := stackPages(50), 0
	c, _ := scanManagers(t, func(action string, r *http.Request) (*http.Response, error) {
		if action == "ListStackResources" && throttled < 6 {
			throttled++
			return discoveryXML(400, `<ErrorResponse><Error><Code>Throttling</Code><Message>Rate exceeded</Message></Error></ErrorResponse>`)
		}
		return answer(action, r)
	})
	if throttled != 6 || !independent(c["aws_vpc_endpoint"]) || c["aws_subnet"].Resources[0].Ownership != "external" {
		t.Fatalf("a throttled request ended the inspection: %+v", c)
	}
}

// CloudFormation creates the new object of a replacement before it deletes the
// old one, and lists only the new one.
func TestManagersUnsettledStacks(t *testing.T) {
	scan := func(status, members string) map[string]inventory.Collection {
		c, _ := scanManagers(t, func(action string, _ *http.Request) (*http.Response, error) {
			return discoveryXML(200, strings.Replace(stackAnswers(members)[action], ">UPDATE_COMPLETE<", ">"+status+"<", 1))
		})
		return c
	}
	replaced := stackMember("AWS::EC2::VPCEndpoint", "vpce-87654321", "UPDATE_COMPLETE") + stackMember("AWS::EC2::Subnet", "subnet-12345678", "UPDATE_COMPLETE")
	for status, unsettled := range map[string]bool{
		"UPDATE_IN_PROGRESS": true, "UPDATE_COMPLETE_CLEANUP_IN_PROGRESS": true, "UPDATE_FAILED": true,
		"UPDATE_ROLLBACK_IN_PROGRESS": true, "UPDATE_ROLLBACK_COMPLETE_CLEANUP_IN_PROGRESS": true, "UPDATE_ROLLBACK_FAILED": true,
		"IMPORT_IN_PROGRESS": true, "IMPORT_ROLLBACK_IN_PROGRESS": true, "IMPORT_ROLLBACK_FAILED": true, "A_LATER_STATUS": true,
		"CREATE_IN_PROGRESS": false, "CREATE_FAILED": false, "CREATE_COMPLETE": false, "ROLLBACK_COMPLETE": false, "DELETE_FAILED": false,
		"UPDATE_COMPLETE": false, "UPDATE_ROLLBACK_COMPLETE": false, "IMPORT_COMPLETE": false, "REVIEW_IN_PROGRESS": false,
	} {
		c := scan(status, replaced)
		old := c["aws_vpc_endpoint"].Resources[0]
		if want := map[bool]string{true: "unknown", false: "account"}[unsettled]; old.Ownership != want || independent(c["aws_vpc_endpoint"]) == unsettled {
			t.Errorf("%s: the replaced endpoint is %+v", status, old)
		}
		// Neither a listed object nor another type is in doubt.
		if c["aws_subnet"].Resources[0].Ownership != "external" || !independent(c["aws_internet_gateway"]) || c["aws_vpc_endpoint"].Status != inventory.Complete {
			t.Errorf("%s: %+v", status, c)
		}
	}
	// The stack of an object that is being created can lack its ID.
	c := scan("CREATE_IN_PROGRESS", stackMember("AWS::EC2::VPCEndpoint", "", "CREATE_IN_PROGRESS"))
	if c["aws_vpc_endpoint"].Resources[0].Ownership != "unknown" || !independent(c["aws_internet_gateway"]) {
		t.Errorf("%+v", c)
	}
}

// Stacks of another account or region say nothing about these objects.
func TestManagersScope(t *testing.T) {
	for _, change := range [][2]string{{":us-east-1:", ":us-west-2:"}, {":123456789012:", ":210987654321:"}, {"arn:aws:", "arn:aws-cn:"}, {":cloudformation:", ":ec2:"}} {
		c, _ := scanManagers(t, func(action string, _ *http.Request) (*http.Response, error) {
			return discoveryXML(200, strings.Replace(stackAnswers("")[action], change[0], change[1], 1))
		})
		for kind, c := range c {
			if c.Status != inventory.Incomplete || independent(c) {
				t.Errorf("%s with a stack %s: %+v", kind, change[1], c)
			}
		}
	}
}

// A type without a documented physical ID gets no proof, so its scan needs no
// permission for the stacks.
func TestManagersWithoutProof(t *testing.T) {
	c := computeFixtureWithEnrichment(t, "aws_sns_topic", inventoryManagers(), func(r *http.Request) (*http.Response, error) {
		if action := tagRequest(t, r); action != "ListTopics" {
			t.Fatalf("unnecessary request %q", action)
		}
		return discoveryXML(200, `<ListTopicsResponse><ListTopicsResult><Topics><member><TopicArn>arn:aws:sns:us-east-1:123456789012:orders</TopicArn></member></Topics></ListTopicsResult></ListTopicsResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || independent(c) {
		t.Fatalf("%+v", c)
	}
}
