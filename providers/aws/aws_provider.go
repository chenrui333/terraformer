// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"os"
	"strconv"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/pkg/errors"
	"github.com/zclconf/go-cty/cty"
)

// Pass *<service>SDKReader, not the full *<service>.Client, through the
// paginator interface for large services. Regenerate after adding operations.
//go:generate go run ./internal/genreaders

type AWSProvider struct { //nolint
	terraformutils.Provider
	region     string
	profile    string
	loadConfig func() (aws.Config, error)
	session    *verifiedSession
}

const GlobalRegion = "aws-global"
const MainRegionPublicPartition = "us-east-1"
const NoRegion = ""

// SupportedGlobalResources should be bound to a default region. AWS doesn't specify in which region default services are
// placed (see  https://docs.aws.amazon.com/general/latest/gr/rande.html), so we shouldn't assume any region as well
var SupportedGlobalResources = []string{
	"budgets",
	"cloudfront",
	"ecrpublic",
	"globalaccelerator",
	"iam",
	"organization",
	"route53",
}

// SupportedEastOnlyResources should be bound to us-east-1 region only, and does not work in any other region.
var SupportedEastOnlyResources = []string{
	"notifications",
	"notificationscontacts",
	"wafv2_cloudfront",
}

// SupportedChatbotResources should be imported once per effective AWS Chatbot API region.
var SupportedChatbotResources = []string{
	"chatbot",
}

// SupportedRegionalOnceResources use regional endpoints but enumerate account-wide inventory, so importing them once
// avoids duplicate output when multiple --regions are supplied.
var SupportedRegionalOnceResources = []string{
	"networkmanager",
}

func (p AWSProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"alb": {
			"sg":     []string{"security_groups", "id"},
			"subnet": []string{"subnets", "id"},
			"alb": []string{
				"load_balancer_arn", "id",
				"listener_arn", "id",
				// TF ALB TG attachment logic doesn't work well with references (doesn't interpolate)
			},
		},
		"auto_scaling": {
			"sg":     []string{"security_groups", "id"},
			"subnet": []string{"vpc_zone_identifier", "id"},
		},
		"ec2_instance": {
			"sg":     []string{"vpc_security_group_ids", "id"},
			"subnet": []string{"subnet_id", "id"},
			"ebs":    []string{"ebs_block_device", "id"},
		},
		"elasticache": {
			"vpc":    []string{"vpc_id", "id"},
			"subnet": []string{"subnet_ids", "id"},
			"sg":     []string{"security_group_ids", "id"},
		},
		"ebs": {
			// TF EBS attachment logic doesn't work well with references (doesn't interpolate)
		},
		"eip": {
			"eni": []string{"network_interface", "id"},
		},
		"ecs": {
			// ECS is not able anymore to support references (doesn't interpolate)
			"subnet": []string{"network_configuration.subnets", "id"},
			"sg":     []string{"network_configuration.security_groups", "id"},
		},
		"eks": {
			"subnet":       []string{"vpc_config.subnet_ids", "id", "subnet_ids", "id"},
			"sg":           []string{"vpc_config.security_group_ids", "id", "remote_access.source_security_group_ids", "id"},
			"auto_scaling": []string{"launch_template.id", "id"},
			"iam": []string{
				"node_role_arn", "arn", "pod_execution_role_arn", "arn", "role_arn", "arn",
				"service_account_role_arn", "arn", "pod_identity_association.role_arn", "arn",
				"target_role_arn", "arn", "principal_arn", "arn",
			},
		},
		"elb": {
			"sg":     []string{"security_groups", "id"},
			"subnet": []string{"subnets", "id"},
		},
		"eni": {
			"subnet": []string{"subnet_id", "id"},
			"sg":     []string{"security_groups", "id"},
		},
		"globalaccelerator": {
			"globalaccelerator": []string{
				"accelerator_arn", "id",
				"listener_arn", "id",
			},
		},
		"igw": {"vpc": []string{"vpc_id", "id"}},
		"identitystore": {
			"identitystore": []string{
				"group_id", "id",
				"member_id", "id",
			},
		},
		"msk": {
			"subnet": []string{"broker_node_group_info.client_subnets", "id"},
			"sg":     []string{"broker_node_group_info.security_groups", "id"},
		},
		"nacl": {
			"subnet": []string{"subnet_ids", "id"},
			"vpc":    []string{"vpc_id", "id"},
		},
		"nat": {
			"subnet": []string{"subnet_id", "id"},
			"eip":    []string{"allocation_id", "id"},
		},
		"organization": {
			"organization": []string{
				"policy_id", "id",
				"parent_id", "id",
				"target_id", "id",
			},
		},
		"opensearch": {
			"opensearch": []string{"domain_arn", "arn"},
			"sg":         []string{"vpc_options.security_group_ids", "id"},
			"subnet":     []string{"vpc_options.subnet_ids", "id"},
		},
		"opensearchserverless": {
			"sg":     []string{"security_group_ids", "id"},
			"subnet": []string{"subnet_ids", "id"},
			"vpc":    []string{"vpc_id", "id"},
		},
		"rds": {
			"subnet": []string{"subnet_ids", "id"},
			"sg":     []string{"vpc_security_group_ids", "id"},
		},
		"route_table": {
			"route_table": []string{"route_table_id", "id"},
			"subnet":      []string{"subnet_id", "id"},
			"vpc":         []string{"vpc_id", "id"},
		},
		"sns": {
			"sns": []string{"topic_arn", "id"},
			"sqs": []string{"endpoint", "arn"},
		},
		"sg": {
			"vpc": []string{"vpc_id", "id"},
			"sg": []string{
				"egress.security_groups", "id",
				"ingress.security_groups", "id",
				"security_group_id", "id",
				"source_security_group_id", "id",
			},
		},
		"subnet":      {"vpc": []string{"vpc_id", "id"}},
		"vpc_network": {"vpc": []string{"vpc_id", "id"}},
		"vpc_endpoint": {
			"vpc":         []string{"vpc_id", "id"},
			"subnet":      []string{"subnet_ids", "id"},
			"sg":          []string{"security_group_ids", "id"},
			"route_table": []string{"route_table_ids", "id"},
		},
		"transit_gateway": {
			"vpc":             []string{"vpc_id", "id"},
			"transit_gateway": []string{"transit_gateway_id", "id"},
			"subnet":          []string{"subnet_ids", "id"},
			"vpn_connection":  []string{"vpn_connection_id", "id"},
		},
		"vpc_peering": {
			"vpc": []string{
				"vpc_id", "id",
				"peer_vpc_id", "id",
			},
		},
		"vpn_gateway": {"vpc": []string{"vpc_id", "id"}},
		"vpn_connection": {
			"customer_gateway": []string{"customer_gateway_id", "id"},
			"vpn_gateway":      []string{"vpn_gateway_id", "id"},
			"transit_gateway":  []string{"transit_gateway_id", "id"},
		},
	}
}

func (p AWSProvider) GetProviderData(_ ...string) map[string]interface{} {
	awsConfig := map[string]interface{}{}

	if p.region == GlobalRegion {
		awsConfig["region"] = MainRegionPublicPartition // For TF to workaround terraform-providers/terraform-provider-aws#1043
	} else if p.region != NoRegion {
		awsConfig["region"] = p.region
	}

	return map[string]interface{}{
		"provider": map[string]interface{}{
			"aws": awsConfig,
		},
	}
}

func (p *AWSProvider) GetConfig() cty.Value {
	region := p.region
	if region == GlobalRegion {
		region = MainRegionPublicPartition
	}
	fields := map[string]cty.Value{"region": cty.StringVal(region), "skip_region_validation": cty.True}
	if s := p.session; s != nil {
		fields["region"] = cty.StringVal(s.cfg.Region)
		fields["access_key"] = cty.StringVal(s.creds.AccessKeyID)
		fields["secret_key"] = cty.StringVal(s.creds.SecretAccessKey)
		fields["token"] = cty.StringVal(s.creds.SessionToken)
	}
	return cty.ObjectVal(fields)
}

func (p *AWSProvider) GetBasicConfig() cty.Value {
	return p.GetConfig()
}

// check projectName in env params
func (p *AWSProvider) Init(args []string) error {
	p.region = ""
	p.profile = ""
	p.loadConfig = nil
	p.session = nil

	if len(args) < 2 {
		if err := clearAWSEnvConfig(false); err != nil {
			return err
		}
		return errors.New("aws: expected 2 init args (region, profile)")
	}

	region := args[0]
	profile := args[1]
	enableSharedConfig, err := awsSDKLoadConfigEnabled()
	if err != nil {
		return err
	}
	if err := clearAWSEnvConfig(region == NoRegion); err != nil {
		return err
	}

	// Terraformer accepts region and profile configuration, so we must detect what env variables to adjust to make Go SDK rely on them. AWS_SDK_LOAD_CONFIG here must be checked to determine correct variable to set.
	if region != GlobalRegion && region != NoRegion {
		envVar := "AWS_REGION"
		if enableSharedConfig {
			envVar = "AWS_DEFAULT_REGION"
		}
		if err := terraformutils.SetEnv(envVar, region); err != nil {
			return err
		}
	}

	if profile != "" && profile != "default" {
		envVar := "AWS_PROFILE"
		if enableSharedConfig {
			envVar = "AWS_DEFAULT_PROFILE"
		}

		if err := terraformutils.SetEnv(envVar, profile); err != nil {
			return err
		}
	}
	p.region = region
	p.profile = profile
	return nil
}

func awsSDKLoadConfigEnabled() (bool, error) {
	value := os.Getenv("AWS_SDK_LOAD_CONFIG")
	if value == "" {
		return false, nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return false, errors.Wrap(err, "parse AWS_SDK_LOAD_CONFIG")
	}
	return enabled, nil
}

func clearAWSEnvConfig(preserveRegion bool) error {
	keys := []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"}
	if !preserveRegion {
		keys = append(keys, "AWS_REGION", "AWS_DEFAULT_REGION")
	}
	for _, key := range keys {
		if err := terraformutils.UnsetEnv(key); err != nil {
			return err
		}
	}
	return nil
}

func (p *AWSProvider) GetName() string {
	return "aws"
}

func (p *AWSProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("aws: " + serviceName + " not supported service")
	}
	args := map[string]interface{}{
		"region":                 p.region,
		"profile":                p.profile,
		"skip_region_validation": true,
	}
	p.Service.SetArgs(args)
	// Share credential resolution only within this initialized region/profile.
	if p.loadConfig == nil {
		source := &AWSService{}
		source.SetArgs(args)
		p.loadConfig = cacheDiscoveryConfig(source.resolveConfig)
	}
	if service, ok := p.Service.(*AwsFacade); ok {
		if target, ok := service.service.(interface {
			bindConfig(func() (aws.Config, error))
		}); ok {
			target.bindConfig(p.loadConfig)
		}
	}
	return nil
}

func cacheDiscoveryConfig(resolve func() (aws.Config, error)) func() (aws.Config, error) {
	var mu sync.Mutex
	var cached *aws.Config
	return func() (aws.Config, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached != nil {
			return *cached, nil
		}
		cfg, err := resolve()
		if err == nil {
			cached = &cfg
		}
		return cfg, err
	}
}

// GetSupportedService returns fresh generators for each import scope. Keep the
// extended constructors behind a compile-time branch, not a runtime filter.
func (p *AWSProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	var services map[string]terraformutils.ServiceGenerator
	if coreOnly {
		services = make(map[string]terraformutils.ServiceGenerator)
	} else {
		services = extendedServices()
	}
	services["alb"] = &AwsFacade{service: &AlbGenerator{}}
	services["auto_scaling"] = &AwsFacade{service: &AutoScalingGenerator{}}
	services["cloudfront"] = &AwsFacade{service: &CloudFrontGenerator{}}
	services["customer_gateway"] = &AwsFacade{service: &CustomerGatewayGenerator{}}
	services["ebs"] = &AwsFacade{service: &EbsGenerator{}}
	services["ec2"] = &AwsFacade{service: &EC2CoreGenerator{}}
	services["ec2_instance"] = &AwsFacade{service: &Ec2Generator{}}
	services["ecr"] = &AwsFacade{service: &EcrGenerator{}}
	services["eip"] = &AwsFacade{service: &ElasticIPGenerator{}}
	services["eks"] = &AwsFacade{service: &EksGenerator{}}
	services["elasticache"] = &AwsFacade{service: &ElastiCacheGenerator{}}
	services["eni"] = &AwsFacade{service: &EniGenerator{}}
	services["iam"] = &AwsFacade{service: &IamGenerator{}}
	services["igw"] = &AwsFacade{service: &IgwGenerator{}}
	services["kms"] = &AwsFacade{service: &KmsGenerator{}}
	services["nacl"] = &AwsFacade{service: &NaclGenerator{}}
	services["nat"] = &AwsFacade{service: &NatGatewayGenerator{}}
	services["rds"] = &AwsFacade{service: &RDSGenerator{}}
	services["route53"] = &AwsFacade{service: &Route53Generator{}}
	services["route_table"] = &AwsFacade{service: &RouteTableGenerator{}}
	services["s3"] = &AwsFacade{service: &S3Generator{}}
	services["sg"] = &AwsFacade{service: &SecurityGenerator{}}
	services["sns"] = &AwsFacade{service: &SnsGenerator{}}
	services["sqs"] = &AwsFacade{service: &SqsGenerator{}}
	services["subnet"] = &AwsFacade{service: &SubnetGenerator{}}
	services["transit_gateway"] = &AwsFacade{service: &TransitGatewayGenerator{}}
	services["vpc"] = &AwsFacade{service: &VpcGenerator{}}
	services["vpc_endpoint"] = &AwsFacade{service: &VpcEndpointGenerator{}}
	services["vpc_endpoint_service"] = &AwsFacade{service: &VpcEndpointServiceGenerator{}}
	services["vpc_peering"] = &AwsFacade{service: &VpcPeeringConnectionGenerator{}}
	services["vpn_connection"] = &AwsFacade{service: &VpnConnectionGenerator{}}
	services["vpn_gateway"] = &AwsFacade{service: &VpnGatewayGenerator{}}
	return services
}

func extendedServices() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"accessanalyzer":        &AwsFacade{service: &AccessAnalyzerGenerator{}},
		"acm":                   &AwsFacade{service: &ACMGenerator{}},
		"api_gateway":           &AwsFacade{service: &APIGatewayGenerator{}},
		"api_gatewayv2":         &AwsFacade{service: &APIGatewayV2Generator{}},
		"appautoscaling":        &AwsFacade{service: &AppAutoscalingGenerator{}},
		"appconfig":             &AwsFacade{service: &AppConfigGenerator{}},
		"appintegrations":       &AwsFacade{service: &AppIntegrationsGenerator{}},
		"apprunner":             &AwsFacade{service: &AppRunnerGenerator{}},
		"appstream":             &AwsFacade{service: &AppStreamGenerator{}},
		"appsync":               &AwsFacade{service: &AppSyncGenerator{}},
		"athena":                &AwsFacade{service: &AthenaGenerator{}},
		"backup":                &AwsFacade{service: &BackupGenerator{}},
		"batch":                 &AwsFacade{service: &BatchGenerator{}},
		"bedrock":               &AwsFacade{service: &BedrockGenerator{}},
		"bedrockagent":          &AwsFacade{service: &BedrockAgentGenerator{}},
		"budgets":               &AwsFacade{service: &BudgetsGenerator{}},
		"cloud9":                &AwsFacade{service: &Cloud9Generator{}},
		"chatbot":               &AwsFacade{service: &ChatbotGenerator{}},
		"chime":                 &AwsFacade{service: &ChimeGenerator{}},
		"chimesdkvoice":         &AwsFacade{service: &ChimeSDKVoiceGenerator{}},
		"cloudformation":        &AwsFacade{service: &CloudFormationGenerator{}},
		"cloudhsm":              &AwsFacade{service: &CloudHsmGenerator{}},
		"cloudtrail":            &AwsFacade{service: &CloudTrailGenerator{}},
		"cloudwatch":            &AwsFacade{service: &CloudWatchGenerator{}},
		"codebuild":             &AwsFacade{service: &CodeBuildGenerator{}},
		"codecommit":            &AwsFacade{service: &CodeCommitGenerator{}},
		"codedeploy":            &AwsFacade{service: &CodeDeployGenerator{}},
		"codepipeline":          &AwsFacade{service: &CodePipelineGenerator{}},
		"cognito":               &AwsFacade{service: &CognitoGenerator{}},
		"comprehend":            &AwsFacade{service: &ComprehendGenerator{}},
		"connect":               &AwsFacade{service: &ConnectGenerator{}},
		"config":                &AwsFacade{service: &ConfigGenerator{}},
		"customerprofiles":      &AwsFacade{service: &CustomerProfilesGenerator{}},
		"datapipeline":          &AwsFacade{service: &DataPipelineGenerator{}},
		"devicefarm":            &AwsFacade{service: &DeviceFarmGenerator{}},
		"detective":             &AwsFacade{service: &DetectiveGenerator{}},
		"dms":                   &AwsFacade{service: &DmsGenerator{}},
		"docdb":                 &AwsFacade{service: &DocDBGenerator{}},
		"dx":                    &AwsFacade{service: &DirectConnectGenerator{}},
		"dynamodb":              &AwsFacade{service: &DynamoDbGenerator{}},
		"ecrpublic":             &AwsFacade{service: &EcrPublicGenerator{}},
		"ecs":                   &AwsFacade{service: &EcsGenerator{}},
		"efs":                   &AwsFacade{service: &EfsGenerator{}},
		"elastic_beanstalk":     &AwsFacade{service: &BeanstalkGenerator{}},
		"elb":                   &AwsFacade{service: &ElbGenerator{}},
		"emr":                   &AwsFacade{service: &EmrGenerator{}},
		"es":                    &AwsFacade{service: &EsGenerator{}},
		"firehose":              &AwsFacade{service: &FirehoseGenerator{}},
		"globalaccelerator":     &AwsFacade{service: &GlobalAcceleratorGenerator{}},
		"glue":                  &AwsFacade{service: &GlueGenerator{}},
		"guardduty":             &AwsFacade{service: &GuardDutyGenerator{}},
		"identitystore":         &AwsFacade{service: &IdentityStoreGenerator{}},
		"ipam":                  &AwsFacade{service: &IPAMGenerator{}},
		"iot":                   &AwsFacade{service: &IotGenerator{}},
		"ivs":                   &AwsFacade{service: &IvsGenerator{}},
		"ivschat":               &AwsFacade{service: &IvsChatGenerator{}},
		"kendra":                &AwsFacade{service: &KendraGenerator{}},
		"kinesis":               &AwsFacade{service: &KinesisGenerator{}},
		"lakeformation":         &AwsFacade{service: &LakeFormationGenerator{}},
		"lambda":                &AwsFacade{service: &LambdaGenerator{}},
		"lexv2models":           &AwsFacade{service: &LexV2ModelsGenerator{}},
		"logs":                  &AwsFacade{service: &LogsGenerator{}},
		"media_convert":         &AwsFacade{service: &MediaConvertGenerator{}},
		"media_package":         &AwsFacade{service: &MediaPackageGenerator{}},
		"media_packagev2":       &AwsFacade{service: &MediaPackageV2Generator{}},
		"memorydb":              &AwsFacade{service: &MemoryDBGenerator{}},
		"medialive":             &AwsFacade{service: &MediaLiveGenerator{}},
		"mq":                    &AwsFacade{service: &MQGenerator{}},
		"msk":                   &AwsFacade{service: &MskGenerator{}},
		"mwaa":                  &AwsFacade{service: &MwaaGenerator{}},
		"neptune":               &AwsFacade{service: &NeptuneGenerator{}},
		"networkfirewall":       &AwsFacade{service: &NetworkFirewallGenerator{}},
		"networkmanager":        &AwsFacade{service: &NetworkManagerGenerator{}},
		"notifications":         &AwsFacade{service: &NotificationsGenerator{}},
		"notificationscontacts": &AwsFacade{service: &NotificationsContactsGenerator{}},
		"organization":          &AwsFacade{service: &OrganizationGenerator{}},
		"opensearch":            &AwsFacade{service: &OpenSearchGenerator{}},
		"opensearchserverless":  &AwsFacade{service: &OpenSearchServerlessGenerator{}},
		"pinpointsmsvoicev2":    &AwsFacade{service: &PinpointSMSVoiceV2Generator{}},
		"pipes":                 &AwsFacade{service: &PipesGenerator{}},
		"quicksight":            &AwsFacade{service: &QuickSightGenerator{}},
		"ram":                   &AwsFacade{service: &ramGenerator{}},
		"rds":                   &AwsFacade{service: &RDSGenerator{}},
		"redshift":              &AwsFacade{service: &RedshiftGenerator{}},
		"redshiftserverless":    &AwsFacade{service: &RedshiftServerlessGenerator{}},
		"rekognition":           &AwsFacade{service: &RekognitionGenerator{}},
		"resourcegroups":        &AwsFacade{service: &ResourceGroupsGenerator{}},
		"route53_resolver":      &AwsFacade{service: &Route53ResolverGenerator{}},
		"s3control":             &AwsFacade{service: &S3ControlGenerator{}},
		"s3tables":              &AwsFacade{service: &S3TablesGenerator{}},
		"sagemaker":             &AwsFacade{service: &SageMakerGenerator{}},
		"scheduler":             &AwsFacade{service: &SchedulerGenerator{}},
		"secretsmanager":        &AwsFacade{service: &SecretsManagerGenerator{}},
		"securityhub":           &AwsFacade{service: &SecurityhubGenerator{}},
		"servicecatalog":        &AwsFacade{service: &ServiceCatalogGenerator{}},
		"ses":                   &AwsFacade{service: &SesGenerator{}},
		"sesv2":                 &AwsFacade{service: &SesV2Generator{}},
		"sfn":                   &AwsFacade{service: &SfnGenerator{}},
		"ssoadmin":              &AwsFacade{service: &SSOAdminGenerator{}},
		"ssm":                   &AwsFacade{service: &SsmGenerator{}},
		"swf":                   &AwsFacade{service: &SWFGenerator{}},
		"transcribe":            &AwsFacade{service: &TranscribeGenerator{}},
		"wafv2_cloudfront":      &AwsFacade{service: NewWafv2CloudfrontGenerator()},
		"wafv2_regional":        &AwsFacade{service: NewWafv2RegionalGenerator()},
		"verifiedaccess":        &AwsFacade{service: &VerifiedAccessGenerator{}},
		"vpclattice":            &AwsFacade{service: &VPCLatticeGenerator{}},
		"vpc_network":           &AwsFacade{service: &vpcNetworkGenerator{}},
		"vpc_peering":           &AwsFacade{service: &VpcPeeringConnectionGenerator{}},
		"vpn_connection":        &AwsFacade{service: &VpnConnectionGenerator{}},
		"vpn_gateway":           &AwsFacade{service: &VpnGatewayGenerator{}},
		"workspaces":            &AwsFacade{service: &WorkspacesGenerator{}},
		"xray":                  &AwsFacade{service: &XrayGenerator{}},
	}
}

func StringValue(value *string) string {
	if value != nil {
		return *value
	}
	return ""
}
