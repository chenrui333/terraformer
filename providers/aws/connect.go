// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/connect"
	connecttypes "github.com/aws/aws-sdk-go-v2/service/connect/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	connectHoursOfOperationResourceType          = "aws_connect_hours_of_operation"
	connectInstanceResourceType                  = "aws_connect_instance"
	connectInstanceStorageConfigResourceType     = "aws_connect_instance_storage_config"
	connectLambdaFunctionAssociationResourceType = "aws_connect_lambda_function_association"
	connectPhoneNumberResourceType               = "aws_connect_phone_number"
	connectQueueResourceType                     = "aws_connect_queue"
	connectQuickConnectResourceType              = "aws_connect_quick_connect"
	connectRoutingProfileResourceType            = "aws_connect_routing_profile"
	connectSecurityProfileResourceType           = "aws_connect_security_profile"
	connectUserResourceType                      = "aws_connect_user"
	connectUserHierarchyGroupResourceType        = "aws_connect_user_hierarchy_group"
	connectUserHierarchyStructureResourceType    = "aws_connect_user_hierarchy_structure"

	connectResourceIDSeparator                  = ":"
	connectLambdaFunctionAssociationIDSeparator = ","
)

var connectAllowEmptyValues = []string{"tags."}

type ConnectGenerator struct {
	AWSService
}

type connectInstanceReference struct {
	id                     string
	identityManagementType connecttypes.DirectoryType
}

type connectOptionalResourceLoader struct {
	name  string
	load  func() error
	types []string
}

func newConnectInstanceReference(instance connecttypes.InstanceSummary) (connectInstanceReference, bool) {
	instanceID := StringValue(instance.Id)
	if instanceID == "" || !connectInstanceImportable(instance) {
		return connectInstanceReference{}, false
	}
	return connectInstanceReference{
		id:                     instanceID,
		identityManagementType: instance.IdentityManagementType,
	}, true
}

func (g *ConnectGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*connectSDKReader)(connect.NewFromConfig(config))

	instances, err := g.loadInstances(svc)
	if err != nil {
		return err
	}
	for _, instance := range instances {
		if err := g.getOptionalConnectResources(
			connectOptionalResourceLoader{name: "instance storage configs", types: []string{"aws_connect_instance_storage_config"}, load: func() error {
				return g.loadInstanceStorageConfigs(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "lambda function associations", types: []string{"aws_connect_lambda_function_association"}, load: func() error {
				return g.loadLambdaFunctionAssociations(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "hours of operation", types: []string{"aws_connect_hours_of_operation"}, load: func() error {
				return g.loadHoursOfOperations(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "queues", types: []string{"aws_connect_queue"}, load: func() error {
				return g.loadQueues(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "quick connects", types: []string{"aws_connect_quick_connect"}, load: func() error {
				return g.loadQuickConnects(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "routing profiles", types: []string{"aws_connect_routing_profile"}, load: func() error {
				return g.loadRoutingProfiles(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "security profiles", types: []string{"aws_connect_security_profile"}, load: func() error {
				return g.loadSecurityProfiles(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "users", types: []string{"aws_connect_user"}, load: func() error {
				return g.loadUsers(svc, instance.id, instance.identityManagementType)
			}},
			connectOptionalResourceLoader{name: "user hierarchy groups", types: []string{"aws_connect_user_hierarchy_group"}, load: func() error {
				return g.loadUserHierarchyGroups(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "user hierarchy structure", types: []string{"aws_connect_user_hierarchy_structure"}, load: func() error {
				return g.loadUserHierarchyStructure(svc, instance.id)
			}},
			connectOptionalResourceLoader{name: "phone numbers", types: []string{"aws_connect_phone_number"}, load: func() error {
				return g.loadPhoneNumbers(svc, instance.id)
			}},
		); err != nil {
			return err
		}
	}
	return nil
}

func (g *ConnectGenerator) loadInstances(svc *connectSDKReader) ([]connectInstanceReference, error) {
	instances := []connectInstanceReference{}
	p := connect.NewListInstancesPaginator(svc, &connect.ListInstancesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		for _, instance := range page.InstanceSummaryList {
			g.countUnready(connectInstanceImportable(instance), connectInstanceResourceType, connectInstanceImportID(StringValue(instance.Id)), awsStateReason(string(instance.InstanceStatus)))
			instanceReference, ok := newConnectInstanceReference(instance)
			if !ok {
				continue
			}
			if resource, ok := newConnectInstanceResource(instance); ok {
				g.Resources = append(g.Resources, resource)
			}
			instances = append(instances, instanceReference)
		}
	}
	return instances, nil
}

func (g *ConnectGenerator) loadInstanceStorageConfigs(svc *connectSDKReader, instanceID string) error {
	for _, resourceType := range connecttypes.InstanceStorageResourceType("").Values() {
		if resourceType == "" {
			continue
		}
		// A region can lack one storage type and still have the others.
		if err := g.loadOptional(fmt.Sprintf("Connect %s storage of instance %q", resourceType, instanceID), func() error {
			return g.loadInstanceStorageConfigsOfType(svc, instanceID, resourceType)
		}, "aws_connect_instance_storage_config"); err != nil {
			return err
		}
	}
	return nil
}

func (g *ConnectGenerator) loadInstanceStorageConfigsOfType(svc *connectSDKReader, instanceID string, resourceType connecttypes.InstanceStorageResourceType) error {
	p := connect.NewListInstanceStorageConfigsPaginator(svc, &connect.ListInstanceStorageConfigsInput{
		InstanceId:   &instanceID,
		ResourceType: resourceType,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, config := range page.StorageConfigs {
			if resource, ok := newConnectInstanceStorageConfigResource(instanceID, resourceType, config); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadLambdaFunctionAssociations(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListLambdaFunctionsPaginator(svc, &connect.ListLambdaFunctionsInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, functionARN := range page.LambdaFunctions {
			if resource, ok := newConnectLambdaFunctionAssociationResource(instanceID, functionARN); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadHoursOfOperations(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListHoursOfOperationsPaginator(svc, &connect.ListHoursOfOperationsInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, hours := range page.HoursOfOperationSummaryList {
			if resource, ok := newConnectHoursOfOperationResource(instanceID, hours); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadQueues(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListQueuesPaginator(svc, &connect.ListQueuesInput{
		InstanceId: &instanceID,
		QueueTypes: []connecttypes.QueueType{connecttypes.QueueTypeStandard},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, queue := range page.QueueSummaryList {
			if resource, ok := newConnectQueueResource(instanceID, queue); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadQuickConnects(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListQuickConnectsPaginator(svc, &connect.ListQuickConnectsInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, quickConnect := range page.QuickConnectSummaryList {
			if resource, ok := newConnectQuickConnectResource(instanceID, quickConnect); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadRoutingProfiles(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListRoutingProfilesPaginator(svc, &connect.ListRoutingProfilesInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, profile := range page.RoutingProfileSummaryList {
			if resource, ok := newConnectRoutingProfileResource(instanceID, profile); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadSecurityProfiles(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListSecurityProfilesPaginator(svc, &connect.ListSecurityProfilesInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, profile := range page.SecurityProfileSummaryList {
			if resource, ok := newConnectSecurityProfileResource(instanceID, profile); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadUsers(svc *connectSDKReader, instanceID string, identityManagementType connecttypes.DirectoryType) error {
	p := connect.NewListUsersPaginator(svc, &connect.ListUsersInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, user := range page.UserSummaryList {
			if resource, ok := newConnectUserResource(instanceID, identityManagementType, user); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadUserHierarchyGroups(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListUserHierarchyGroupsPaginator(svc, &connect.ListUserHierarchyGroupsInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, summary := range page.UserHierarchyGroupSummaryList {
			groupID := StringValue(summary.Id)
			if groupID == "" {
				continue
			}
			output, err := svc.DescribeUserHierarchyGroup(context.TODO(), &connect.DescribeUserHierarchyGroupInput{
				HierarchyGroupId: &groupID,
				InstanceId:       &instanceID,
			})
			if err != nil {
				if err := g.skipOptional(fmt.Sprintf("Connect user hierarchy group %q", groupID), err, "aws_connect_user_hierarchy_group"); err != nil {
					return err
				}
				continue
			}
			if output == nil || output.HierarchyGroup == nil {
				continue
			}
			if resource, ok := newConnectUserHierarchyGroupResource(instanceID, *output.HierarchyGroup); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadUserHierarchyStructure(svc *connectSDKReader, instanceID string) error {
	output, err := svc.DescribeUserHierarchyStructure(context.TODO(), &connect.DescribeUserHierarchyStructureInput{InstanceId: &instanceID})
	if err != nil {
		if connectNotFound(err) {
			return nil
		}
		return err
	}
	if output == nil || output.HierarchyStructure == nil {
		return nil
	}
	if resource, ok := newConnectUserHierarchyStructureResource(instanceID, *output.HierarchyStructure); ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *ConnectGenerator) loadPhoneNumbers(svc *connectSDKReader, instanceID string) error {
	if err := g.loadOptional(fmt.Sprintf("Connect phone numbers of instance %q", instanceID), func() error {
		return g.loadPhoneNumbersForInput(svc, &connect.ListPhoneNumbersV2Input{InstanceId: &instanceID})
	}, "aws_connect_phone_number"); err != nil {
		return err
	}
	return g.loadOptional(fmt.Sprintf("Connect traffic distribution groups of instance %q", instanceID), func() error {
		return g.loadTrafficDistributionGroupPhoneNumbers(svc, instanceID)
	}, "aws_connect_phone_number")
}

func (g *ConnectGenerator) loadTrafficDistributionGroupPhoneNumbers(svc *connectSDKReader, instanceID string) error {
	p := connect.NewListTrafficDistributionGroupsPaginator(svc, &connect.ListTrafficDistributionGroupsInput{InstanceId: &instanceID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, group := range page.TrafficDistributionGroupSummaryList {
			targetARN := connectTrafficDistributionGroupTargetARN(group)
			if targetARN == "" {
				continue
			}
			if err := g.loadOptional(fmt.Sprintf("Connect phone numbers of %q", targetARN), func() error {
				return g.loadPhoneNumbersForInput(svc, &connect.ListPhoneNumbersV2Input{TargetArn: &targetARN})
			}, "aws_connect_phone_number"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) loadPhoneNumbersForInput(svc *connectSDKReader, input *connect.ListPhoneNumbersV2Input) error {
	p := connect.NewListPhoneNumbersV2Paginator(svc, input)
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, summary := range page.ListPhoneNumbersSummaryList {
			phoneNumberID := StringValue(summary.PhoneNumberId)
			if phoneNumberID == "" {
				continue
			}
			output, err := svc.DescribePhoneNumber(context.TODO(), &connect.DescribePhoneNumberInput{PhoneNumberId: &phoneNumberID})
			if err != nil {
				if err := g.skipOptional(fmt.Sprintf("Connect phone number %q", phoneNumberID), err, "aws_connect_phone_number"); err != nil {
					return err
				}
				continue
			}
			if output == nil || output.ClaimedPhoneNumberSummary == nil {
				continue
			}
			if status := output.ClaimedPhoneNumberSummary.PhoneNumberStatus; status != nil {
				g.countUnready(connectPhoneNumberImportable(*output.ClaimedPhoneNumberSummary), connectPhoneNumberResourceType, connectPhoneNumberImportID(StringValue(output.ClaimedPhoneNumberSummary.PhoneNumberId)), awsStateReason(string(status.Status)))
			}
			if resource, ok := newConnectPhoneNumberResource(*output.ClaimedPhoneNumberSummary); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ConnectGenerator) getOptionalConnectResources(loaders ...connectOptionalResourceLoader) error {
	for _, loader := range loaders {
		if err := g.loadOptional("Connect "+loader.name, loader.load, loader.types...); err != nil {
			return err
		}
	}
	return nil
}

func newConnectInstanceResource(instance connecttypes.InstanceSummary) (terraformutils.Resource, bool) {
	instanceID := StringValue(instance.Id)
	instanceAlias := StringValue(instance.InstanceAlias)
	if instanceID == "" || instanceAlias == "" || !connectInstanceImportable(instance) || !connectInstanceResourceReconstructable(instance) {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"identity_management_type": string(instance.IdentityManagementType),
		"instance_alias":           instanceAlias,
	}
	if instance.InboundCallsEnabled != nil {
		attributes["inbound_calls_enabled"] = strconv.FormatBool(*instance.InboundCallsEnabled)
	}
	if instance.OutboundCallsEnabled != nil {
		attributes["outbound_calls_enabled"] = strconv.FormatBool(*instance.OutboundCallsEnabled)
	}
	return terraformutils.NewResource(
		connectInstanceImportID(instanceID),
		connectResourceName("instance", instanceAlias, instanceID),
		connectInstanceResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectInstanceStorageConfigResource(instanceID string, resourceType connecttypes.InstanceStorageResourceType, config connecttypes.InstanceStorageConfig) (terraformutils.Resource, bool) {
	associationID := StringValue(config.AssociationId)
	resourceTypeValue := string(resourceType)
	if instanceID == "" || associationID == "" || resourceTypeValue == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		connectInstanceStorageConfigImportID(instanceID, associationID, resourceTypeValue),
		connectResourceName("instance_storage_config", instanceID, resourceTypeValue, associationID),
		connectInstanceStorageConfigResourceType,
		"aws",
		map[string]string{
			"association_id": associationID,
			"instance_id":    instanceID,
			"resource_type":  resourceTypeValue,
		},
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectLambdaFunctionAssociationResource(instanceID, functionARN string) (terraformutils.Resource, bool) {
	if instanceID == "" || functionARN == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		connectLambdaFunctionAssociationImportID(instanceID, functionARN),
		connectResourceName("lambda_function_association", instanceID, functionARN),
		connectLambdaFunctionAssociationResourceType,
		"aws",
		map[string]string{
			"function_arn": functionARN,
			"instance_id":  instanceID,
		},
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectHoursOfOperationResource(instanceID string, hours connecttypes.HoursOfOperationSummary) (terraformutils.Resource, bool) {
	resourceID := StringValue(hours.Id)
	if instanceID == "" || resourceID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, resourceID, "hours_of_operation_id")
	if name := StringValue(hours.Name); name != "" {
		attributes["name"] = name
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, resourceID),
		connectResourceName("hours_of_operation", instanceID, StringValue(hours.Name), resourceID),
		connectHoursOfOperationResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectQueueResource(instanceID string, queue connecttypes.QueueSummary) (terraformutils.Resource, bool) {
	queueID := StringValue(queue.Id)
	if instanceID == "" || queueID == "" || queue.QueueType == connecttypes.QueueTypeAgent {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, queueID, "queue_id")
	if name := StringValue(queue.Name); name != "" {
		attributes["name"] = name
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, queueID),
		connectResourceName("queue", instanceID, StringValue(queue.Name), queueID),
		connectQueueResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectQuickConnectResource(instanceID string, quickConnect connecttypes.QuickConnectSummary) (terraformutils.Resource, bool) {
	quickConnectID := StringValue(quickConnect.Id)
	if instanceID == "" || quickConnectID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, quickConnectID, "quick_connect_id")
	if name := StringValue(quickConnect.Name); name != "" {
		attributes["name"] = name
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, quickConnectID),
		connectResourceName("quick_connect", instanceID, StringValue(quickConnect.Name), quickConnectID),
		connectQuickConnectResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectRoutingProfileResource(instanceID string, profile connecttypes.RoutingProfileSummary) (terraformutils.Resource, bool) {
	profileID := StringValue(profile.Id)
	if instanceID == "" || profileID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, profileID, "routing_profile_id")
	if name := StringValue(profile.Name); name != "" {
		attributes["name"] = name
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, profileID),
		connectResourceName("routing_profile", instanceID, StringValue(profile.Name), profileID),
		connectRoutingProfileResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectSecurityProfileResource(instanceID string, profile connecttypes.SecurityProfileSummary) (terraformutils.Resource, bool) {
	profileID := StringValue(profile.Id)
	if instanceID == "" || profileID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, profileID, "security_profile_id")
	if name := StringValue(profile.Name); name != "" {
		attributes["name"] = name
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, profileID),
		connectResourceName("security_profile", instanceID, StringValue(profile.Name), profileID),
		connectSecurityProfileResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectUserResource(instanceID string, identityManagementType connecttypes.DirectoryType, user connecttypes.UserSummary) (terraformutils.Resource, bool) {
	userID := StringValue(user.Id)
	if instanceID == "" || userID == "" || !connectUserResourceReconstructable(identityManagementType) {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, userID, "user_id")
	if username := StringValue(user.Username); username != "" {
		attributes["name"] = username
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, userID),
		connectResourceName("user", instanceID, StringValue(user.Username), userID),
		connectUserResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectUserHierarchyGroupResource(instanceID string, group connecttypes.HierarchyGroup) (terraformutils.Resource, bool) {
	groupID := StringValue(group.Id)
	if instanceID == "" || groupID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := connectChildAttributes(instanceID, groupID, "hierarchy_group_id")
	if name := StringValue(group.Name); name != "" {
		attributes["name"] = name
	}
	if parentGroupID := connectHierarchyGroupParentID(group); parentGroupID != "" {
		attributes["parent_group_id"] = parentGroupID
	}
	return terraformutils.NewResource(
		connectTwoPartImportID(instanceID, groupID),
		connectResourceName("user_hierarchy_group", instanceID, StringValue(group.Name), groupID),
		connectUserHierarchyGroupResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectUserHierarchyStructureResource(instanceID string, structure connecttypes.HierarchyStructure) (terraformutils.Resource, bool) {
	if instanceID == "" || !connectHierarchyStructureConfigured(structure) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		connectInstanceImportID(instanceID),
		connectResourceName("user_hierarchy_structure", instanceID),
		connectUserHierarchyStructureResourceType,
		"aws",
		map[string]string{
			"instance_id": instanceID,
		},
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newConnectPhoneNumberResource(phoneNumber connecttypes.ClaimedPhoneNumberSummary) (terraformutils.Resource, bool) {
	phoneNumberID := StringValue(phoneNumber.PhoneNumberId)
	targetARN := StringValue(phoneNumber.TargetArn)
	if phoneNumberID == "" || targetARN == "" || phoneNumber.PhoneNumberCountryCode == "" || phoneNumber.PhoneNumberType == "" || !connectPhoneNumberImportable(phoneNumber) {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"country_code": string(phoneNumber.PhoneNumberCountryCode),
		"target_arn":   targetARN,
		"type":         string(phoneNumber.PhoneNumberType),
	}
	if description := StringValue(phoneNumber.PhoneNumberDescription); description != "" {
		attributes["description"] = description
	}
	return terraformutils.NewResource(
		connectPhoneNumberImportID(phoneNumberID),
		connectResourceName("phone_number", StringValue(phoneNumber.PhoneNumber), phoneNumberID),
		connectPhoneNumberResourceType,
		"aws",
		attributes,
		connectAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func connectChildAttributes(instanceID, resourceID, resourceIDField string) map[string]string {
	return map[string]string{
		"instance_id":   instanceID,
		resourceIDField: resourceID,
	}
}

func connectInstanceImportID(instanceID string) string {
	return instanceID
}

func connectInstanceStorageConfigImportID(instanceID, associationID, resourceType string) string {
	return strings.Join([]string{instanceID, associationID, resourceType}, connectResourceIDSeparator)
}

func connectLambdaFunctionAssociationImportID(instanceID, functionARN string) string {
	return strings.Join([]string{instanceID, functionARN}, connectLambdaFunctionAssociationIDSeparator)
}

func connectTwoPartImportID(instanceID, resourceID string) string {
	return strings.Join([]string{instanceID, resourceID}, connectResourceIDSeparator)
}

func connectPhoneNumberImportID(phoneNumberID string) string {
	return phoneNumberID
}

func connectResourceName(parts ...string) string {
	var name strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name.Len() > 0 {
			name.WriteString("_")
		}
		name.WriteString(strconv.Itoa(len(part)))
		name.WriteString("_")
		name.WriteString(part)
	}
	return name.String()
}

func connectInstanceImportable(instance connecttypes.InstanceSummary) bool {
	return instance.InstanceStatus == "" || instance.InstanceStatus == connecttypes.InstanceStatusActive
}

func connectInstanceResourceReconstructable(instance connecttypes.InstanceSummary) bool {
	return instance.IdentityManagementType != connecttypes.DirectoryTypeExistingDirectory
}

func connectUserResourceReconstructable(identityManagementType connecttypes.DirectoryType) bool {
	return identityManagementType != connecttypes.DirectoryTypeConnectManaged
}

func connectHierarchyStructureConfigured(structure connecttypes.HierarchyStructure) bool {
	return structure.LevelOne != nil ||
		structure.LevelTwo != nil ||
		structure.LevelThree != nil ||
		structure.LevelFour != nil ||
		structure.LevelFive != nil
}

func connectHierarchyGroupParentID(group connecttypes.HierarchyGroup) string {
	groupID := StringValue(group.Id)
	if groupID == "" || group.HierarchyPath == nil {
		return ""
	}
	parentID := ""
	for _, levelID := range connectHierarchyPathIDs(*group.HierarchyPath) {
		if levelID == "" {
			continue
		}
		if levelID == groupID {
			return parentID
		}
		parentID = levelID
	}
	return parentID
}

func connectHierarchyPathIDs(path connecttypes.HierarchyPath) []string {
	return []string{
		connectHierarchyGroupSummaryID(path.LevelOne),
		connectHierarchyGroupSummaryID(path.LevelTwo),
		connectHierarchyGroupSummaryID(path.LevelThree),
		connectHierarchyGroupSummaryID(path.LevelFour),
		connectHierarchyGroupSummaryID(path.LevelFive),
	}
}

func connectHierarchyGroupSummaryID(group *connecttypes.HierarchyGroupSummary) string {
	if group == nil {
		return ""
	}
	return StringValue(group.Id)
}

func connectPhoneNumberImportable(phoneNumber connecttypes.ClaimedPhoneNumberSummary) bool {
	if phoneNumber.PhoneNumberStatus == nil {
		return true
	}
	return phoneNumber.PhoneNumberStatus.Status == "" || phoneNumber.PhoneNumberStatus.Status == connecttypes.PhoneNumberWorkflowStatusClaimed
}

func connectTrafficDistributionGroupTargetARN(group connecttypes.TrafficDistributionGroupSummary) string {
	if !connectTrafficDistributionGroupImportable(group) {
		return ""
	}
	if arn := StringValue(group.Arn); arn != "" {
		return arn
	}
	if id := StringValue(group.Id); strings.HasPrefix(id, "arn:") {
		return id
	}
	return ""
}

func connectTrafficDistributionGroupImportable(group connecttypes.TrafficDistributionGroupSummary) bool {
	return group.Status == "" || group.Status == connecttypes.TrafficDistributionGroupStatusActive
}

func connectNotFound(err error) bool {
	var notFound *connecttypes.ResourceNotFoundException
	return errors.As(err, &notFound)
}
