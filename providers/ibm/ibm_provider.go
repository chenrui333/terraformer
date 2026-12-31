// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"errors"
	"net/http"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const DefaultRegion = "us-south"
const NoRegion = ""

var (
	errMissingICAPIKey           = errors.New("set IC_API_KEY env var")
	errInvalidCDToolchainTarget  = errors.New("IBM_CD_TOOLCHAIN_TARGET must be a GUID")
	cdToolchainTargetGUIDPattern = lazyregexp.New("^[0-9a-fA-F]{8}-([0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$")
)

type IBMProvider struct { //nolint
	terraformutils.Provider
	ResourceGroup string
	Region        string
	VPC           string
	filtered      map[string]map[string]int      // see DroppedByFilters
	duplicates    map[string][]importreport.Skip // see DroppedDuplicates
}

func (p *IBMProvider) Init(args []string) error {
	p.ResourceGroup = ""
	p.Region = ""
	p.VPC = ""
	if err := terraformutils.UnsetEnv("IC_REGION"); err != nil {
		return err
	}

	if len(args) < 3 {
		return errors.New("ibm: expected 3 init args (resource group, region, vpc)")
	}

	resourceGroup := args[0]
	region := args[1]
	vpc := args[2]
	if len(args) == 4 {
		// Older plans stored the Certificate Manager --cis flag before --vpc.
		vpc = args[3]
	}
	if region == NoRegion {
		region = DefaultRegion
	}
	if err := terraformutils.SetEnv("IC_REGION", region); err != nil {
		return err
	}
	p.ResourceGroup = resourceGroup
	p.Region = region
	p.VPC = vpc
	return nil
}

func (p *IBMProvider) ValidateImport(resources []string) error {
	if os.Getenv("IC_API_KEY") == "" {
		return errMissingICAPIKey
	}
	if serviceRequested(resources, "ibm_cd_toolchain") {
		if err := validateCDToolchainTarget(); err != nil {
			return err
		}
	}
	return checkEndpointNames(resources)
}

func validateCDToolchainTarget() error {
	targetTcID := os.Getenv("IBM_CD_TOOLCHAIN_TARGET")
	if targetTcID != "" && !cdToolchainTargetGUIDPattern.MatchString(targetTcID) {
		return errInvalidCDToolchainTarget
	}
	return nil
}

func serviceRequested(resources []string, service string) bool {
	for _, resource := range resources {
		if resource == service || resource == "*" {
			return true
		}
	}
	return false
}

// Throttled reports that IBM Cloud still limits the requests after all retries.
// Its SDK, the older one and the one for object storage have different errors.
func (*IBMProvider) Throttled(err error) bool {
	if problem, ok := errors.AsType[*core.HTTPProblem](err); ok {
		return problem.Response != nil && problem.Response.StatusCode == http.StatusTooManyRequests
	}
	type statusCode interface {
		error
		StatusCode() int
	}
	if failure, ok := errors.AsType[statusCode](err); ok {
		return failure.StatusCode() == http.StatusTooManyRequests
	}
	type httpStatusCode interface {
		error
		HTTPStatusCode() int
	}
	failure, ok := errors.AsType[httpStatusCode](err)
	return ok && failure.HTTPStatusCode() == http.StatusTooManyRequests
}

func (p *IBMProvider) GetName() string {
	return "ibm"
}

func (p *IBMProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"ibm": map[string]interface{}{
				"region": p.Region,
			},
		},
	}
}

func (IBMProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"ibm_is_vpc_routing_table": {
			"ibm_is_vpc": []string{"vpc", "id"},
		},
		"ibm_is_subnet": {
			"ibm_is_vpc":            []string{"vpc", "id"},
			"ibm_is_public_gateway": []string{"public_gateway", "id"},
		},
		"ibm_is_vpc_address_prefix": {
			"ibm_is_vpc": []string{"vpc", "id"},
		},
		"ibm_is_lb": {
			"ibm_is_vpc":            []string{"vpc", "id"},
			"ibm_is_subnet":         []string{"subnets", "id"},
			"ibm_is_security_group": []string{"security_groups", "id"},
		},
		"ibm_is_instance": {
			"ibm_is_vpc":            []string{"vpc", "id"},
			"ibm_is_image":          []string{"image", "id"},
			"ibm_is_subnet":         []string{"primary_network_interface.subnet", "id"},
			"ibm_is_security_group": []string{"primary_network_interface.security_groups", "id"},
			"ibm_is_volume":         []string{"volume", "id"},
		},
		"ibm_is_security_group": {
			"ibm_is_vpc": []string{"vpc", "id"},
		},
		"ibm_is_network_acl": {
			"ibm_is_vpc":    []string{"vpc", "id"},
			"ibm_is_subnet": []string{"subnets", "id"},
		},
		"ibm_is_public_gateway": {
			"ibm_is_vpc":         []string{"vpc", "id"},
			"ibm_is_floating_ip": []string{"floating_ip.id", "id"},
		},
		"ibm_container_vpc_cluster": {
			"ibm_is_vpc":    []string{"vpc_id", "id"},
			"ibm_is_subnet": []string{"zones.subnet_id", "id"},
		},
		"ibm_vpe_gateway": {
			"ibm_is_vpc":            []string{"vpc", "id"},
			"ibm_is_security_group": []string{"security_groups", "id"},
			"ibm_is_subnet":         []string{"ips.subnet", "id"},
		},
		"ibm_is_vpn_gateway": {
			"ibm_is_subnet": []string{"subnet", "id"},
		},
	}
}

func (p *IBMProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"ibm_kp":                            &KPGenerator{},
		"ibm_container_vpc_cluster":         &VPCClusterGenerator{},
		"ibm_container_cluster":             &ContainerClusterGenerator{},
		"ibm_cos":                           &COSGenerator{},
		"ibm_database_elasticsearch":        &DatabaseElasticSearchGenerator{},
		"ibm_database_etcd":                 &DatabaseETCDGenerator{},
		"ibm_database_mongo":                &DatabaseMongoGenerator{},
		"ibm_database_postgresql":           &DatabasePostgresqlGenerator{},
		"ibm_database_rabbitmq":             &DatabaseRabbitMQGenerator{},
		"ibm_database_redis":                &DatabaseRedisGenerator{},
		"ibm_iam":                           &IAMGenerator{},
		"ibm_is_instance_group":             &InstanceGroupGenerator{},
		"ibm_is_vpc":                        &VPCGenerator{},
		"ibm_is_vpc_address_prefix":         &VPCAddressPrefixGenerator{},
		"ibm_is_vpc_routing_table":          &VPCRoutingTableGenerator{},
		"ibm_is_subnet":                     &SubnetGenerator{},
		"ibm_is_instance":                   &InstanceGenerator{},
		"ibm_is_security_group":             &SecurityGroupGenerator{},
		"ibm_cis":                           &CISGenerator{},
		"ibm_is_network_acl":                &NetworkACLGenerator{},
		"ibm_is_public_gateway":             &PublicGatewayGenerator{},
		"ibm_is_volume":                     &VolumeGenerator{},
		"ibm_is_vpn_gateway":                &VPNGatewayGenerator{},
		"ibm_is_lb":                         &LBGenerator{},
		"ibm_is_ssh_key":                    &SSHKeyGenerator{},
		"ibm_is_floating_ip":                &FloatingIPGenerator{},
		"ibm_is_image":                      &ImageGenerator{},
		"ibm_is_ipsec_policy":               &IpsecGenerator{},
		"ibm_is_ike_policy":                 &IkeGenerator{},
		"ibm_is_flow_log":                   &FlowLogGenerator{},
		"ibm_is_instance_template":          &InstanceTemplateGenerator{},
		"ibm_private_dns":                   &privateDNSTemplateGenerator{},
		"ibm_direct_link":                   &DLGenerator{},
		"ibm_transit_gateway":               &TGGenerator{},
		"ibm_vpe_gateway":                   &VPEGenerator{},
		"ibm_satellite_control_plane":       &SatelliteControlPlaneGenerator{},
		"ibm_satellite_data_plane":          &SatelliteDataPlaneGenerator{},
		"ibm_secrets_manager":               &SecretsManagerGenerator{},
		"ibm_continuous_delivery":           &ContinuousDeliveryGenerator{},
		"ibm_cd_toolchain":                  &ToolchainGenerator{},
		"ibm_cloud_sysdig_monitor":          &MonitoringGenerator{},
		"ibm_cloud_watson_studio":           &WatsonStudioGenerator{},
		"ibm_cloud_watson_machine_learning": &WatsonMachineLearningGenerator{},
		"ibm_cloudant":                      &CloudantGenerator{},
		"ibm_code_engine":                   &CodeEngineGenerator{},
	}
}

func (p *IBMProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("IBM: " + serviceName + " not supported service")
	}

	p.Service.SetArgs(map[string]interface{}{
		"resource_group": p.ResourceGroup,
		"region":         p.Region,
		"vpc":            p.VPC,
	})
	return nil
}
