// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"io"
	"net/http"
	"net/http/httptest"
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

// Attachments come from the list of volumes, but do not have their tags.
func TestVolumeTagsDoNotHideSelectedAttachments(t *testing.T) {
	for _, tc := range []struct {
		filters []string
		tags    int
	}{
		{[]string{"Type=ebs_volume;Name=tags.env;Value=prod"}, 1},
		{[]string{"Type=ebs_volume;Name=tags.env;Value=prod", "volume_attachment=vai-1"}, 0},
		{[]string{"Name=tags.env;Value=prod"}, 1},
		{[]string{"Name=tags.env"}, 0}, // The API needs a value.
	} {
		requests, tags := 0, 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.Form.Get("Filter.1.Name") != "" {
				tags++
			}
			_, _ = io.WriteString(w, `<DescribeVolumesResponse><requestId>1</requestId><volumeSet/></DescribeVolumesResponse>`)
		}))
		g := &EbsGenerator{}
		g.SetProviderName("aws")
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		client := ec2.NewFromConfig(aws.Config{Region: "us-west-2", BaseEndpoint: aws.String(server.URL), Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")})
		if err := g.loadVolumes((*ec2SDKReader)(client)); err != nil || requests != 1 || tags != tc.tags {
			t.Errorf("%v: %d requests, %d with tags, want %d, error = %v", tc.filters, requests, tags, tc.tags, err)
		}
		server.Close()
	}
}

// "Name=tags.env" selects every object that has the tag.
func TestTagFilterWithoutValue(t *testing.T) {
	service := AWSService{}
	service.SetProviderName("aws")
	if err := service.ParseFilters([]string{"Name=tags.env"}); err != nil {
		t.Fatal(err)
	}
	if got := (&EC2CoreGenerator{AWSService: service}).ec2CoreTagFilters("placement_group"); len(got) != 0 {
		t.Errorf("EC2 gets a tag filter without a value: %v", got)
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
	const pipeline, definition = "datapipeline_pipeline", "datapipeline_pipeline_definition"
	if ids := dataPipelinePipelineIDFilter([]terraformutils.ResourceFilter{filter(pipeline, "id", "a"), filter(definition, "parameter_value.id", "x")}); ids != nil {
		t.Errorf("Data Pipeline reads only %v", ids)
	}
	if ids := dataPipelinePipelineIDFilter([]terraformutils.ResourceFilter{filter(pipeline, "id", "a"), filter(definition, "pipeline_id", "b")}); len(ids) != 2 {
		t.Errorf("Data Pipeline reads %v, want a and b", ids)
	}
}
