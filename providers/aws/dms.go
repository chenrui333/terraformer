// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/databasemigrationservice"
	dmstypes "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

const (
	dmsCertificateResourceType            = "aws_dms_certificate"
	dmsEventSubscriptionResourceType      = "aws_dms_event_subscription"
	dmsReplicationConfigResourceType      = "aws_dms_replication_config"
	dmsReplicationInstanceResourceType    = "aws_dms_replication_instance"
	dmsReplicationSubnetGroupResourceType = "aws_dms_replication_subnet_group"
	dmsEndpointResourceType               = "aws_dms_endpoint"
	dmsReplicationTaskResourceType        = "aws_dms_replication_task"
	dmsS3EndpointResourceType             = "aws_dms_s3_endpoint"

	dmsEventSubscriptionStatusActive = "active"

	dmsEventSubscriptionSourceTypeReplicationInstance = "replication-instance"
	dmsEventSubscriptionSourceTypeReplicationTask     = "replication-task"

	dmsReplicationInstanceStatusAvailable = "available"
	dmsReplicationTaskStatusReady         = "ready"
	dmsReplicationTaskStatusRunning       = "running"
	dmsReplicationTaskStatusStopped       = "stopped"

	dmsEndpointEngineS3 = "s3"
)

var dmsAllowEmptyValues = []string{"tags.", "^enabled$"}
var dmsS3EndpointAllowEmptyValues = []string{"tags.", "^enable_statistics$", "^rfc_4180$"}

type DmsGenerator struct {
	AWSService
}

type dmsOptionalResourceLoader struct {
	kind string
	name string
	load func() error
}

func (g *DmsGenerator) loadOptionalResources(loaders []dmsOptionalResourceLoader) error {
	for _, loader := range loaders {
		if !awsWantsTypes(g.Filter, "dms_", loader.kind) {
			continue
		}
		if err := loader.load(); err != nil {
			if dmsOptionalResourceErrorSkippable(err) {
				log.Printf("Skipping DMS %s: not found", loader.name)
				continue
			}
			return awsDiscoveryError("DMS "+loader.name, err)
		}
	}
	return nil
}

func dmsOptionalResourceErrorSkippable(err error) bool {
	var notFound *dmstypes.ResourceNotFoundFault
	return errors.As(err, &notFound)
}

func (g *DmsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*databasemigrationserviceSDKReader)(databasemigrationservice.NewFromConfig(config))

	if err := g.loadReplicationInstances(svc); err != nil {
		return awsDiscoveryError("DMS replication instances", err)
	}
	if err := g.loadReplicationSubnetGroups(svc); err != nil {
		return awsDiscoveryError("DMS replication subnet groups", err)
	}
	if err := g.loadEndpoints(svc); err != nil {
		return awsDiscoveryError("DMS endpoints", err)
	}
	if err := g.loadReplicationTasks(svc); err != nil {
		return awsDiscoveryError("DMS replication tasks", err)
	}
	if err := g.loadOptionalResources([]dmsOptionalResourceLoader{
		{kind: "dms_certificate", name: "certificates", load: func() error { return g.loadCertificates(svc) }},
		{kind: "dms_event_subscription", name: "event subscriptions", load: func() error { return g.loadEventSubscriptions(svc) }},
		{kind: "dms_replication_config", name: "replication configs", load: func() error { return g.loadReplicationConfigs(svc) }},
	}); err != nil {
		return err
	}

	return nil
}

// A single DescribeEndpoints scan covers both regular and S3 endpoints. Only
// narrow it when every selected kind has an exact identifier filter.
func (g *DmsGenerator) describeFilters(name string, kinds ...string) ([]dmstypes.Filter, bool) {
	var ids map[string]bool
	for _, kind := range kinds {
		if !awsWantsTypes(g.Filter, "dms_", kind) {
			continue
		}
		values := awsLookupValues(g.Filter, kind, "id")
		if values == nil {
			return nil, true
		}
		if ids == nil {
			ids = values
		} else {
			maps.Copy(ids, values)
		}
	}
	if len(ids) == 0 {
		return nil, false
	}
	return []dmstypes.Filter{{Name: &name, Values: slices.Sorted(maps.Keys(ids))}}, true
}

func (g *DmsGenerator) loadReplicationInstances(svc *databasemigrationserviceSDKReader) error {
	filters, wanted := g.describeFilters("replication-instance-id", "dms_replication_instance")
	if !wanted {
		return nil
	}
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeReplicationInstancesPaginator(svc, &databasemigrationservice.DescribeReplicationInstancesInput{Filters: filters})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeReplicationInstances", page.Marker, false); err != nil {
			return err
		}
		for _, instance := range page.ReplicationInstances {
			g.countUnready(dmsReplicationInstanceImportable(instance), dmsReplicationInstanceResourceType, StringValue(instance.ReplicationInstanceIdentifier), awsStateReason(StringValue(instance.ReplicationInstanceStatus)))
			if resource, ok := newDMSReplicationInstanceResource(instance); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *DmsGenerator) loadReplicationSubnetGroups(svc *databasemigrationserviceSDKReader) error {
	filters, wanted := g.describeFilters("replication-subnet-group-id", "dms_replication_subnet_group")
	if !wanted {
		return nil
	}
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeReplicationSubnetGroupsPaginator(svc, &databasemigrationservice.DescribeReplicationSubnetGroupsInput{Filters: filters})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeReplicationSubnetGroups", page.Marker, false); err != nil {
			return err
		}
		for _, group := range page.ReplicationSubnetGroups {
			g.countUnready(aws.ToBool(group.IsReadOnly) || dmsStableStatusImportable(StringValue(group.SubnetGroupStatus)), dmsReplicationSubnetGroupResourceType, StringValue(group.ReplicationSubnetGroupIdentifier), awsStateReason(StringValue(group.SubnetGroupStatus)))
			if resource, ok := newDMSReplicationSubnetGroupResource(group); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *DmsGenerator) loadEndpoints(svc *databasemigrationserviceSDKReader) error {
	filters, wanted := g.describeFilters("endpoint-id", "dms_endpoint", "dms_s3_endpoint")
	if !wanted {
		return nil
	}
	regular := awsWantsTypes(g.Filter, "dms_", "dms_endpoint")
	s3 := awsWantsTypes(g.Filter, "dms_", "dms_s3_endpoint")
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeEndpointsPaginator(svc, &databasemigrationservice.DescribeEndpointsInput{Filters: filters})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeEndpoints", page.Marker, false); err != nil {
			return err
		}
		for _, endpoint := range page.Endpoints {
			if regular {
				g.countUnready(aws.ToBool(endpoint.IsReadOnly) || strings.EqualFold(StringValue(endpoint.EngineName), dmsEndpointEngineS3) || dmsStableStatusImportable(StringValue(endpoint.Status)), dmsEndpointResourceType, StringValue(endpoint.EndpointIdentifier), awsStateReason(StringValue(endpoint.Status)))
				if resource, ok := newDMSEndpointResource(endpoint); ok {
					g.Resources = append(g.Resources, resource)
				}
			}
			if s3 {
				g.countUnready(aws.ToBool(endpoint.IsReadOnly) || !strings.EqualFold(StringValue(endpoint.EngineName), dmsEndpointEngineS3) || dmsStableStatusImportable(StringValue(endpoint.Status)), dmsS3EndpointResourceType, dmsS3EndpointImportID(endpoint), awsStateReason(StringValue(endpoint.Status)))
				if resource, ok := newDMSS3EndpointResource(endpoint); ok {
					g.Resources = append(g.Resources, resource)
				}
			}
		}
	}
	return nil
}

func (g *DmsGenerator) loadReplicationTasks(svc *databasemigrationserviceSDKReader) error {
	filters, wanted := g.describeFilters("replication-task-id", "dms_replication_task")
	if !wanted {
		return nil
	}
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeReplicationTasksPaginator(svc, &databasemigrationservice.DescribeReplicationTasksInput{Filters: filters})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeReplicationTasks", page.Marker, false); err != nil {
			return err
		}
		for _, task := range page.ReplicationTasks {
			g.countUnready(dmsReplicationTaskImportable(task), dmsReplicationTaskResourceType, StringValue(task.ReplicationTaskIdentifier), awsStateReason(StringValue(task.Status)))
			if resource, ok := newDMSReplicationTaskResource(task); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *DmsGenerator) loadCertificates(svc *databasemigrationserviceSDKReader) error {
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeCertificatesPaginator(svc, &databasemigrationservice.DescribeCertificatesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeCertificates", page.Marker, false); err != nil {
			return err
		}
		for _, certificate := range page.Certificates {
			if resource, ok := newDMSCertificateResource(certificate); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *DmsGenerator) loadEventSubscriptions(svc *databasemigrationserviceSDKReader) error {
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeEventSubscriptionsPaginator(svc, &databasemigrationservice.DescribeEventSubscriptionsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeEventSubscriptions", page.Marker, false); err != nil {
			return err
		}
		for _, subscription := range page.EventSubscriptionsList {
			g.countUnready(strings.EqualFold(StringValue(subscription.Status), dmsEventSubscriptionStatusActive), dmsEventSubscriptionResourceType, StringValue(subscription.CustSubscriptionId), awsStateReason(StringValue(subscription.Status)))
			if resource, ok := newDMSEventSubscriptionResource(subscription); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *DmsGenerator) loadReplicationConfigs(svc *databasemigrationserviceSDKReader) error {
	seen := awsPageTokens{}
	p := databasemigrationservice.NewDescribeReplicationConfigsPaginator(svc, &databasemigrationservice.DescribeReplicationConfigsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeReplicationConfigs", page.Marker, false); err != nil {
			return err
		}
		for _, config := range page.ReplicationConfigs {
			if resource, ok := newDMSReplicationConfigResource(config); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newDMSCertificateResource(certificate dmstypes.Certificate) (terraformutils.Resource, bool) {
	identifier := StringValue(certificate.CertificateIdentifier)
	if identifier == "" || !dmsCertificateImportable(certificate) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewSimpleResource(
		identifier,
		dmsResourceName("certificate", identifier),
		dmsCertificateResourceType,
		"aws",
		dmsAllowEmptyValues,
	), true
}

func newDMSEventSubscriptionResource(subscription dmstypes.EventSubscription) (terraformutils.Resource, bool) {
	name := StringValue(subscription.CustSubscriptionId)
	if name == "" || !dmsEventSubscriptionImportable(subscription) {
		return terraformutils.Resource{}, false
	}
	attributes := dmsStringSliceAttributes("event_categories", subscription.EventCategoriesList)
	if !subscription.Enabled {
		attributes["enabled"] = strconv.FormatBool(subscription.Enabled)
	}
	additionalFields := map[string]interface{}{}
	if len(subscription.EventCategoriesList) == 0 {
		// DMS omits categories for all-category subscriptions, but Terraform still requires an explicit empty set.
		additionalFields["event_categories"] = []interface{}{}
	}
	return terraformutils.NewResource(
		name,
		dmsResourceName("event-subscription", name),
		dmsEventSubscriptionResourceType,
		"aws",
		attributes,
		dmsAllowEmptyValues,
		additionalFields,
	), true
}

func newDMSReplicationConfigResource(config dmstypes.ReplicationConfig) (terraformutils.Resource, bool) {
	importID := dmsReplicationConfigImportID(config)
	if importID == "" || !dmsReplicationConfigImportable(config) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		importID,
		dmsReplicationConfigResourceName(config),
		dmsReplicationConfigResourceType,
		"aws",
		dmsReplicationConfigAttributes(config),
		dmsAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newDMSReplicationInstanceResource(instance dmstypes.ReplicationInstance) (terraformutils.Resource, bool) {
	identifier := StringValue(instance.ReplicationInstanceIdentifier)
	if identifier == "" || !dmsReplicationInstanceImportable(instance) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewSimpleResource(
		identifier,
		dmsResourceName("replication-instance", identifier),
		dmsReplicationInstanceResourceType,
		"aws",
		dmsAllowEmptyValues,
	), true
}

func newDMSReplicationSubnetGroupResource(group dmstypes.ReplicationSubnetGroup) (terraformutils.Resource, bool) {
	identifier := StringValue(group.ReplicationSubnetGroupIdentifier)
	if identifier == "" || (group.IsReadOnly != nil && *group.IsReadOnly) || !dmsStableStatusImportable(StringValue(group.SubnetGroupStatus)) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewSimpleResource(
		identifier,
		dmsResourceName("replication-subnet-group", identifier),
		dmsReplicationSubnetGroupResourceType,
		"aws",
		dmsAllowEmptyValues,
	), true
}

func newDMSEndpointResource(endpoint dmstypes.Endpoint) (terraformutils.Resource, bool) {
	identifier := StringValue(endpoint.EndpointIdentifier)
	if identifier == "" || !dmsEndpointImportable(endpoint) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewSimpleResource(
		identifier,
		dmsResourceName("endpoint", identifier),
		dmsEndpointResourceType,
		"aws",
		dmsAllowEmptyValues,
	), true
}

func newDMSS3EndpointResource(endpoint dmstypes.Endpoint) (terraformutils.Resource, bool) {
	identifier := dmsS3EndpointImportID(endpoint)
	if identifier == "" || !dmsS3EndpointImportable(endpoint) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		identifier,
		dmsResourceName("s3-endpoint", identifier),
		dmsS3EndpointResourceType,
		"aws",
		dmsS3EndpointAttributes(endpoint),
		dmsS3EndpointAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newDMSReplicationTaskResource(task dmstypes.ReplicationTask) (terraformutils.Resource, bool) {
	identifier := StringValue(task.ReplicationTaskIdentifier)
	if identifier == "" || !dmsReplicationTaskImportable(task) {
		return terraformutils.Resource{}, false
	}
	// Current task status does not imply permission to start it on apply.
	return terraformutils.NewResource(
		identifier,
		dmsResourceName("replication-task", identifier),
		dmsReplicationTaskResourceType,
		"aws",
		map[string]string{"start_replication_task": "false"},
		dmsAllowEmptyValues,
		nil,
	), true
}

// The provider copies this password from the response, and an update without it
// would send Kafka settings that lack it.
const dmsKeyPasswordReason = "the password of its Kafka client key would be written to configuration and state"

func (g *DmsGenerator) PostConvertHook() error {
	if err := g.SkipRefreshed(importreport.ReasonCredential, dmsEndpointResourceType, dmsKeyPasswordReason, terraformutils.HoldsAny("kafka_settings.ssl_client_key_password")); err != nil {
		return err
	}
	for _, r := range g.Resources {
		for _, field := range []string{"replication_settings", "replication_task_settings"} {
			if settings, _ := r.Item[field].(string); settings != "" {
				r.Item[field] = dmsConfigurableSettings(settings)
			}
		}
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != dmsEndpointResourceType {
			continue
		}
		// The provider flattens a missing port as zero. A Secrets Manager
		// endpoint cannot also specify any direct connection credentials.
		if arn, _ := r.Item["secrets_manager_arn"].(string); arn != "" {
			delete(r.Item, "port")
			delete(r.Item, "server_name")
			delete(r.Item, "username")
			delete(r.Item, "password")
		}
	}
	return nil
}

// dmsConfigurableSettings drops what AWS reports in replication settings but the
// provider rejects in configuration: the read-only log destination, and any log
// context value while logging is off.
func dmsConfigurableSettings(settings string) string {
	document, err := typedjson.UnmarshalObject([]byte(settings))
	if err != nil {
		return settings
	}
	logging, _ := document["Logging"].(map[string]any)
	fields := len(logging)
	delete(logging, "CloudWatchLogGroup")
	delete(logging, "CloudWatchLogStream")
	if logging["EnableLogging"] != true {
		delete(logging, "EnableLogContext")
	}
	if len(logging) == fields {
		return settings
	}
	configurable, err := json.Marshal(document)
	if err != nil {
		return settings
	}
	return string(configurable)
}

func dmsResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "dms-resource"
	}
	return strings.Join(cleanParts, "/")
}

func dmsReplicationConfigImportID(config dmstypes.ReplicationConfig) string {
	return StringValue(config.ReplicationConfigArn)
}

func dmsReplicationConfigResourceName(config dmstypes.ReplicationConfig) string {
	arnSuffix := arnLastSegment(dmsReplicationConfigImportID(config), ":")
	return dmsResourceName("replication-config", StringValue(config.ReplicationConfigIdentifier), arnSuffix)
}

func dmsS3EndpointImportID(endpoint dmstypes.Endpoint) string {
	return StringValue(endpoint.EndpointIdentifier)
}

func dmsCertificateImportable(certificate dmstypes.Certificate) bool {
	return StringValue(certificate.CertificatePem) != "" || len(certificate.CertificateWallet) > 0
}

func dmsStringSliceAttributes(prefix string, values []string) map[string]string {
	attributes := map[string]string{
		prefix + ".#": strconv.Itoa(len(values)),
	}
	for i, value := range values {
		attributes[prefix+"."+strconv.Itoa(i)] = value
	}
	return attributes
}

func dmsEventSubscriptionImportable(subscription dmstypes.EventSubscription) bool {
	return strings.EqualFold(StringValue(subscription.Status), dmsEventSubscriptionStatusActive) &&
		dmsEventSubscriptionSourceTypeImportable(StringValue(subscription.SourceType)) &&
		StringValue(subscription.SnsTopicArn) != ""
}

func dmsEventSubscriptionSourceTypeImportable(sourceType string) bool {
	switch strings.ToLower(sourceType) {
	case dmsEventSubscriptionSourceTypeReplicationInstance, dmsEventSubscriptionSourceTypeReplicationTask:
		return true
	default:
		return false
	}
}

func dmsReplicationConfigImportable(config dmstypes.ReplicationConfig) bool {
	if config.IsReadOnly != nil && *config.IsReadOnly {
		return false
	}
	return StringValue(config.ReplicationConfigArn) != "" &&
		StringValue(config.ReplicationConfigIdentifier) != "" &&
		config.ReplicationType != "" &&
		StringValue(config.SourceEndpointArn) != "" &&
		StringValue(config.TargetEndpointArn) != "" &&
		StringValue(config.TableMappings) != "" &&
		dmsReplicationConfigComputeConfigImportable(config.ComputeConfig)
}

func dmsReplicationConfigComputeConfigImportable(computeConfig *dmstypes.ComputeConfig) bool {
	return computeConfig != nil &&
		StringValue(computeConfig.ReplicationSubnetGroupId) != "" &&
		computeConfig.MaxCapacityUnits != nil &&
		*computeConfig.MaxCapacityUnits > 0
}

func dmsReplicationConfigAttributes(config dmstypes.ReplicationConfig) map[string]string {
	attributes := map[string]string{
		"compute_config.#":              "1",
		"replication_config_identifier": StringValue(config.ReplicationConfigIdentifier),
		"replication_type":              string(config.ReplicationType),
		"source_endpoint_arn":           StringValue(config.SourceEndpointArn),
		// Like tasks, an import never implies permission to start replication.
		"start_replication":   "false",
		"table_mappings":      StringValue(config.TableMappings),
		"target_endpoint_arn": StringValue(config.TargetEndpointArn),
	}
	if settings := StringValue(config.ReplicationSettings); settings != "" {
		attributes["replication_settings"] = settings
	}
	if settings := StringValue(config.SupplementalSettings); settings != "" {
		attributes["supplemental_settings"] = settings
	}
	if config.ComputeConfig == nil {
		return attributes
	}

	computeConfig := config.ComputeConfig
	attributes["compute_config.0.replication_subnet_group_id"] = StringValue(computeConfig.ReplicationSubnetGroupId)
	attributes["compute_config.0.max_capacity_units"] = strconv.Itoa(int(*computeConfig.MaxCapacityUnits))
	if value := StringValue(computeConfig.AvailabilityZone); value != "" {
		attributes["compute_config.0.availability_zone"] = value
	}
	if value := StringValue(computeConfig.DnsNameServers); value != "" {
		attributes["compute_config.0.dns_name_servers"] = value
	}
	if value := StringValue(computeConfig.KmsKeyId); value != "" {
		attributes["compute_config.0.kms_key_id"] = value
	}
	if computeConfig.MinCapacityUnits != nil {
		attributes["compute_config.0.min_capacity_units"] = strconv.Itoa(int(*computeConfig.MinCapacityUnits))
	}
	if computeConfig.MultiAZ != nil {
		attributes["compute_config.0.multi_az"] = strconv.FormatBool(*computeConfig.MultiAZ)
	}
	if value := StringValue(computeConfig.PreferredMaintenanceWindow); value != "" {
		attributes["compute_config.0.preferred_maintenance_window"] = value
	}
	for key, value := range dmsStringSliceAttributes("compute_config.0.vpc_security_group_ids", computeConfig.VpcSecurityGroupIds) {
		attributes[key] = value
	}
	return attributes
}

func dmsReplicationInstanceImportable(instance dmstypes.ReplicationInstance) bool {
	return strings.EqualFold(StringValue(instance.ReplicationInstanceStatus), dmsReplicationInstanceStatusAvailable)
}

func dmsEndpointImportable(endpoint dmstypes.Endpoint) bool {
	if (endpoint.IsReadOnly != nil && *endpoint.IsReadOnly) || strings.EqualFold(StringValue(endpoint.EngineName), dmsEndpointEngineS3) {
		return false
	}
	return dmsStableStatusImportable(StringValue(endpoint.Status))
}

func dmsS3EndpointImportable(endpoint dmstypes.Endpoint) bool {
	if !strings.EqualFold(StringValue(endpoint.EngineName), dmsEndpointEngineS3) {
		return false
	}
	if endpoint.IsReadOnly != nil && *endpoint.IsReadOnly {
		return false
	}
	if dmsS3EndpointImportID(endpoint) == "" ||
		endpoint.EndpointType == "" ||
		!dmsStableStatusImportable(StringValue(endpoint.Status)) ||
		!dmsS3EndpointSettingsImportable(endpoint.S3Settings) {
		return false
	}
	if strings.EqualFold(string(endpoint.EndpointType), string(dmstypes.ReplicationEndpointTypeValueSource)) {
		return StringValue(endpoint.S3Settings.ExternalTableDefinition) != ""
	}
	return true
}

func dmsS3EndpointSettingsImportable(settings *dmstypes.S3Settings) bool {
	return settings != nil &&
		StringValue(settings.BucketName) != "" &&
		StringValue(settings.ServiceAccessRoleArn) != ""
}

func dmsS3EndpointAttributes(endpoint dmstypes.Endpoint) map[string]string {
	settings := endpoint.S3Settings
	attributes := map[string]string{
		"bucket_name":             StringValue(settings.BucketName),
		"endpoint_id":             dmsS3EndpointImportID(endpoint),
		"endpoint_type":           strings.ToLower(string(endpoint.EndpointType)),
		"service_access_role_arn": StringValue(settings.ServiceAccessRoleArn),
	}
	if value := StringValue(endpoint.CertificateArn); value != "" {
		attributes["certificate_arn"] = value
	}
	if value := StringValue(endpoint.KmsKeyId); value != "" {
		attributes["kms_key_arn"] = value
	}
	if endpoint.SslMode != "" {
		attributes["ssl_mode"] = string(endpoint.SslMode)
	}
	if value := StringValue(settings.BucketFolder); value != "" {
		attributes["bucket_folder"] = value
	}
	if value := StringValue(settings.ExternalTableDefinition); value != "" {
		attributes["external_table_definition"] = value
	}
	if settings.EnableStatistics != nil {
		attributes["enable_statistics"] = strconv.FormatBool(*settings.EnableStatistics)
	}
	if settings.Rfc4180 != nil {
		attributes["rfc_4180"] = strconv.FormatBool(*settings.Rfc4180)
	}
	return attributes
}

func dmsReplicationTaskImportable(task dmstypes.ReplicationTask) bool {
	switch strings.ToLower(StringValue(task.Status)) {
	case dmsReplicationTaskStatusReady, dmsReplicationTaskStatusRunning, dmsReplicationTaskStatusStopped:
		return true
	default:
		return false
	}
}

func dmsStableStatusImportable(status string) bool {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		return false
	}
	unsafeFragments := []string{
		"creat",
		"delet",
		"fail",
		"modif",
		"moving",
		"starting",
		"stopping",
		"testing",
		"upgrading",
	}
	for _, fragment := range unsafeFragments {
		if strings.Contains(status, fragment) {
			return false
		}
	}
	return true
}
