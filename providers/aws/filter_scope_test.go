// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/chenrui333/terraformer/terraformutils"
)

// An import can select several services. A filter for one of them must not
// empty the others.
func TestFilterForAnotherService(t *testing.T) {
	filters := []terraformutils.ResourceFilter{{ServiceName: "vpc", FieldPath: "id", AcceptableValues: []string{"vpc-1"}}}
	service := AWSService{Service: terraformutils.Service{Filter: filters}}
	for kind, loads := range map[string]func(...string) bool{
		"ebs_volume":              (&EbsGenerator{AWSService: service}).shouldLoadEBSResource,
		"volume_attachment":       (&EbsGenerator{AWSService: service}).shouldLoadEBSResource,
		"placement_group":         (&EC2CoreGenerator{AWSService: service}).shouldLoadEC2CoreResource,
		"ec2_host":                (&EC2CoreGenerator{AWSService: service}).shouldLoadEC2CoreResource,
		"efs_file_system":         (&EfsGenerator{AWSService: service}).shouldLoadEFSResource,
		"vpc_ipam_pool":           (&IPAMGenerator{AWSService: service}).shouldLoadIPAMResource,
		"memorydb_acl":            (&MemoryDBGenerator{AWSService: service}).shouldLoadMemoryDBResource,
		"neptune_cluster":         (&NeptuneGenerator{AWSService: service}).shouldLoadNeptuneResource,
		"networkmanager_site":     (&NetworkManagerGenerator{AWSService: service}).shouldLoadNetworkManagerResource,
		"ec2_transit_gateway":     (&TransitGatewayGenerator{AWSService: service}).shouldLoadTransitGatewayResource,
		"verifiedaccess_instance": (&VerifiedAccessGenerator{AWSService: service}).shouldLoadVerifiedAccessResource,
		"vpclattice_service":      (&VPCLatticeGenerator{AWSService: service}).shouldLoadVPCLatticeResource,
	} {
		if !loads(kind) || !loads("aws_"+kind) {
			t.Errorf("a VPC filter stops the import of %s", kind)
		}
	}
	ec2Filters := []terraformutils.ResourceFilter{{ServiceName: "ec2_transit_gateway", FieldPath: "id", AcceptableValues: []string{"tgw-1"}}}
	if g := (&EC2CoreGenerator{AWSService: AWSService{Service: terraformutils.Service{Filter: ec2Filters}}}); !g.shouldLoadEC2CoreResource("ec2_host") {
		t.Error("a transit gateway filter stops the import of hosts")
	}
}

// Attachments come from the list of volumes, but do not have their tags. Only
// the instances of selected objects may be read.
func TestVolumeDiscoveryReadsOnlyWhatIsSelected(t *testing.T) {
	attachment := (&EbsGenerator{}).volumeAttachmentID("/dev/b", "vol-b", "i-b")
	const volumes = `<DescribeVolumesResponse><volumeSet>
		<item><volumeId>vol-a</volumeId><tagSet><item><key>env</key><value>prod</value></item></tagSet><attachmentSet><item><volumeId>vol-a</volumeId><instanceId>i-a</instanceId><device>/dev/a</device><status>attached</status></item></attachmentSet></item>
		<item><volumeId>vol-b</volumeId><attachmentSet><item><volumeId>vol-b</volumeId><instanceId>i-b</instanceId><device>/dev/b</device><status>attached</status></item></attachmentSet></item>
		<item><volumeId>vol-c</volumeId><tagSet><item><key>env</key><value>test</value></item></tagSet><attachmentSet><item><volumeId>vol-c</volumeId><instanceId>i-c</instanceId><device>/dev/c</device><status>attached</status></item></attachmentSet></item>
	</volumeSet></DescribeVolumesResponse>`
	for _, tc := range []struct {
		filters            []string
		asks, reads, found string
	}{
		{[]string{"Type=ebs_volume;Name=tags.env;Value=prod"}, "tag:env=prod", "i-a", "vol-a"},
		{[]string{"Type=ebs_volume;Name=tags.env;Value=prod", "volume_attachment=" + attachment}, "=", "i-a i-b", "vol-a " + attachment},
		{[]string{"Type=ebs_volume;Name=tags.env;Value=prod:test", "volume_attachment=" + attachment}, "=", "i-a i-b i-c", "vol-a " + attachment + " vol-c"},
		{[]string{"ebs_volume=vol-a:vol-c", "Name=id;Value=vol-c"}, "=", "i-c", "vol-c"},
		{[]string{"Name=id;Value=" + attachment}, "=", "i-b", attachment},
	} {
		asks := ""
		var reads, found []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.Form.Get("Action") == "DescribeVolumes" {
				asks = r.Form.Get("Filter.1.Name") + "=" + r.Form.Get("Filter.1.Value.1")
				_, _ = io.WriteString(w, volumes)
				return
			}
			reads = append(reads, r.Form.Get("InstanceId.1"))
			_, _ = io.WriteString(w, `<DescribeInstancesResponse><reservationSet/></DescribeInstancesResponse>`)
		}))
		g := &EbsGenerator{}
		g.SetProviderName("aws")
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		client := ec2.NewFromConfig(aws.Config{Region: "us-west-2", BaseEndpoint: aws.String(server.URL), Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")})
		if err := g.loadVolumes((*ec2SDKReader)(client)); err != nil {
			t.Error(err)
		}
		server.Close()
		for _, r := range g.Resources {
			found = append(found, r.InstanceState.ID)
		}
		if got := strings.Join(found, " "); asks != tc.asks || strings.Join(reads, " ") != tc.reads || got != tc.found {
			t.Errorf("%v: asks for %s, reads %v, finds %s; want %s, %s, %s", tc.filters, asks, reads, got, tc.asks, tc.reads, tc.found)
		}
	}
}

// A volume with Multi-Attach has several instances, and it is never a root
// device. No instance has to be read for it.
func TestMultiAttachVolumesNeedNoInstance(t *testing.T) {
	first, second := (&EbsGenerator{}).volumeAttachmentID("/dev/m", "vol-m", "i-a"), (&EbsGenerator{}).volumeAttachmentID("/dev/m", "vol-m", "i-b")
	for filter, want := range map[string]string{
		"volume_attachment=" + first: first,
		"ebs_volume=vol-m":           "vol-m",
		"unrelated=x":                "vol-m " + first + " " + second,
	} {
		g := &EbsGenerator{AWSService: discoveryService(nil)}
		g.SetProviderName("aws")
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.Form.Get("Action") != "DescribeVolumes" {
				w.WriteHeader(http.StatusForbidden) // nobody may read the instances
				return
			}
			_, _ = io.WriteString(w, `<DescribeVolumesResponse><volumeSet><item><volumeId>vol-m</volumeId><multiAttachEnabled>true</multiAttachEnabled><attachmentSet>
				<item><volumeId>vol-m</volumeId><instanceId>i-a</instanceId><device>/dev/m</device><status>attached</status></item>
				<item><volumeId>vol-m</volumeId><instanceId>i-b</instanceId><device>/dev/m</device><status>attached</status></item>
			</attachmentSet></item></volumeSet></DescribeVolumesResponse>`)
		}))
		client := ec2.NewFromConfig(aws.Config{Region: "us-west-2", BaseEndpoint: aws.String(server.URL), RetryMaxAttempts: 1, Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")})
		if err := g.loadVolumes((*ec2SDKReader)(client)); err != nil {
			t.Errorf("%s: %v", filter, err)
		}
		server.Close()
		var found []string
		for _, r := range g.Resources {
			found = append(found, r.InstanceState.ID)
		}
		if got := strings.Join(found, " "); got != want {
			t.Errorf("%s: found %s, want %s", filter, got, want)
		}
	}
}

// One request returns all policies of a queue. Each type has its own filters.
func TestSqsFiltersEachPolicyOfAQueue(t *testing.T) {
	const base = "https://sqs.us-east-1.amazonaws.com/123456789012/"
	for _, tc := range []struct {
		filters      []string
		found, reads string
	}{
		{[]string{"sqs_queue='" + base + "a'", "sqs_queue_policy='" + base + "b'", "Type=sqs_queue_redrive_policy;Name=queue_url;Value='" + base + "b'"},
			"queue=a queue_policy=b", "a b"},
		{[]string{"sqs_queue='" + base + "a'", "sqs_queue_policy='" + base + "b'", "Type=sqs_queue_redrive_policy;Name=queue_url;Value='" + base + "a'"},
			"queue=a queue_policy=b queue_redrive_policy=a", "a b"},
		{[]string{"Name=id;Value='" + base + "a'", "sqs_queue_policy='" + base + "a':'" + base + "b'"}, "queue=a queue_policy=a", "a"},
		{[]string{"sqs_queue='" + base + "a'"}, "queue=a queue_policy=a queue_redrive_policy=a", "a"},
	} {
		var reads, found []string
		g := &SqsGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("X-Amz-Target") == "AmazonSQS.ListQueues" {
				return sqsDiscoveryResponse(200, `{"QueueUrls":["`+base+`a","`+base+`b"]}`)
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			name := "a"
			if strings.Contains(string(body), base+"b") {
				name = "b"
			}
			reads = append(reads, name)
			return sqsDiscoveryResponse(200, `{"Attributes":{"Policy":"{\"Version\":\"2012-10-17\"}","RedrivePolicy":"{\"maxReceiveCount\":5}"}}`)
		})}
		g.SetProviderName("aws")
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		for _, r := range g.Resources {
			found = append(found, strings.TrimPrefix(r.InstanceInfo.Type, "aws_sqs_")+"="+strings.TrimPrefix(r.InstanceState.ID, base))
		}
		slices.Sort(found)
		if got := strings.Join(found, " "); got != tc.found || strings.Join(reads, " ") != tc.reads {
			t.Errorf("%v: found %s by reading %v, want %s and %s", tc.filters, got, reads, tc.found, tc.reads)
		}
	}
}

// "Name=tags.env" selects every object that has the tag.
func TestTagFilterWithoutValue(t *testing.T) {
	service := AWSService{}
	service.SetProviderName("aws")
	if err := service.ParseFilters([]string{"Name=tags.env"}); err != nil {
		t.Fatal(err)
	}
	if got := (&EC2CoreGenerator{AWSService: service}).ec2CoreTagFilters("placement_group"); len(got) != 1 || aws.ToString(got[0].Name) != "tag-key" || !slices.Equal(got[0].Values, []string{"env"}) {
		t.Errorf("EC2 gets the filters %v", got)
	}
	if got := (&IPAMGenerator{AWSService: service}).tagFilters("vpc_ipam"); len(got) != 0 {
		t.Errorf("IPAM gets the filters %v", got)
	}
	g := &APIGatewayGenerator{AWSService: service}
	if g.shouldFilterRestAPI(types.RestApi{Id: aws.String("a"), Tags: map[string]string{"env": "prod"}}) || !g.shouldFilterRestAPI(types.RestApi{Id: aws.String("b")}) {
		t.Error("the filter does not select exactly the APIs with the tag")
	}
}

// A child that its own filter selects must be read, whatever the filter of its
// parent selects. A parent filter on an attribute has no answer before refresh.
func TestSelectedChildOfUnselectedParent(t *testing.T) {
	filter := func(kind, field, value string) terraformutils.ResourceFilter {
		return terraformutils.ResourceFilter{ServiceName: kind, FieldPath: field, AcceptableValues: []string{value}}
	}
	service := func(filters ...terraformutils.ResourceFilter) AWSService {
		return AWSService{Service: terraformutils.Service{Filter: filters}}
	}
	sqs := &SqsGenerator{AWSService: service(filter("sqs_queue", "id", "a"), filter("sqs_queue_policy", "id", "b"))}
	if sqs.shouldLoadQueueAttributeResources(newSqsQueueResource("a", "a")) || !sqs.shouldLoadQueueAttributeResources(newSqsQueueResource("b", "b")) {
		t.Error("SQS does not read exactly the queue of the selected policy")
	}
	sqs = &SqsGenerator{AWSService: service(filter("", "id", "a"), terraformutils.ResourceFilter{ServiceName: "sqs_queue_policy", FieldPath: "id", AcceptableValues: []string{"a", "b"}})}
	if !sqs.shouldLoadQueueAttributeResources(newSqsQueueResource("a", "a")) || sqs.shouldLoadQueueAttributeResources(newSqsQueueResource("b", "b")) {
		t.Error("SQS reads a queue that an ID filter without a type leaves out")
	}
	sqs = &SqsGenerator{AWSService: service(filter("sqs_queue", "id", "a"), filter("sqs_queue_policy", "policy", "x"))}
	if !sqs.shouldLoadQueueAttributeResources(newSqsQueueResource("a", "a")) || sqs.shouldLoadQueueAttributeResources(newSqsQueueResource("b", "b")) {
		t.Error("an attribute of a policy widens the selected queues")
	}
	appConfig := &AppConfigGenerator{AWSService: service(filter(appConfigApplicationResourceType, "tags.env", "prod"), filter(appConfigEnvironmentResourceType, "name", "live"))}
	if !appConfig.shouldLoadEnvironments("app") {
		t.Error("AppConfig does not read the environments")
	}
	appSync := &AppSyncGenerator{AWSService: service(filter(appSyncGraphQLAPIResourceType, "tags.env", "prod"), filter(appSyncDataSourceResourceType, "type", "HTTP"))}
	if !appSync.shouldLoadAPIChildResourceType(appSyncDataSourceResourceType, "api") {
		t.Error("AppSync does not read the data sources")
	}
}
