// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var ssmAllowEmptyValues = []string{"tags."}

var ssmServiceSettingIDs = []string{
	"/ssm/appmanager/appmanager-enabled",
	"/ssm/automation/customer-script-log-destination",
	"/ssm/automation/customer-script-log-group-name",
	"/ssm/automation/enable-adaptive-concurrency",
	"/ssm/documents/console/public-sharing-permission",
	"/ssm/managed-instance/activation-tier",
	"/ssm/managed-instance/default-ec2-instance-management-role",
	"/ssm/opsinsights/opscenter",
	"/ssm/parameter-store/default-parameter-tier",
	"/ssm/parameter-store/high-throughput-enabled",
}

type SsmGenerator struct {
	AWSService
}

type ssmOptionalResourceLoader struct {
	name  string
	load  func() error
	types []string
}

func (g *SsmGenerator) InitialCleanup() {
	if len(g.Filter) == 0 {
		return
	}
	var resources []terraformutils.Resource
	for _, resource := range g.Resources {
		allPredicatesTrue := true
		for _, filter := range g.Filter {
			if filter.FieldPath != "id" {
				continue
			}
			allPredicatesTrue = allPredicatesTrue && ssmInitialIDFilterMatchesResource(filter, resource)
		}
		if allPredicatesTrue && !terraformutils.ContainsResource(resources, resource) {
			resources = append(resources, resource)
		}
	}
	g.Resources = resources
}

func (g *SsmGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ssmSDKReader)(ssm.NewFromConfig(config))

	if err := g.addParameters(svc); err != nil {
		return err
	}

	return g.loadOptionalResources([]ssmOptionalResourceLoader{
		{name: "documents", types: []string{"aws_ssm_document"}, load: func() error { return g.addDocuments(svc) }},
		{name: "associations", types: []string{"aws_ssm_association"}, load: func() error { return g.addAssociations(svc) }},
		{name: "maintenance windows", types: []string{"aws_ssm_maintenance_window", "aws_ssm_maintenance_window_target", "aws_ssm_maintenance_window_task"}, load: func() error { return g.addMaintenanceWindows(svc) }},
		{name: "patch baselines", types: []string{"aws_ssm_patch_baseline"}, load: func() error { return g.addPatchBaselines(svc) }},
		{name: "default patch baselines", types: []string{"aws_ssm_default_patch_baseline"}, load: func() error { return g.addDefaultPatchBaselines(svc) }},
		{name: "patch groups", types: []string{"aws_ssm_patch_group"}, load: func() error { return g.addPatchGroups(svc) }},
		{name: "resource data syncs", types: []string{"aws_ssm_resource_data_sync"}, load: func() error { return g.addResourceDataSyncs(svc) }},
		{name: "activations", types: []string{"aws_ssm_activation"}, load: func() error { return g.addActivations(svc) }},
		{name: "service settings", types: []string{"aws_ssm_service_setting"}, load: func() error { return g.addServiceSettings(svc) }},
	})
}

func (g *SsmGenerator) addParameters(svc *ssmSDKReader) error {
	p := ssm.NewDescribeParametersPaginator(svc, &ssm.DescribeParametersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, parameter := range page.Parameters {
			name := StringValue(parameter.Name)
			if name == "" {
				continue
			}
			if !ssmPlaintextType(string(parameter.Type)) {
				if err := g.skipResource(importreport.ReasonCredential, "ssm_parameter", name, ssmDecryptedReason); err != nil {
					return err
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				name,
				name,
				"aws_ssm_parameter",
				"aws",
				ssmAllowEmptyValues,
			))
		}
	}
	return nil
}

const ssmDecryptedReason = "the provider decrypts SecureString values, which would be written to configuration and state"

// Only these types are stored unencrypted. The provider asks AWS to decrypt
// any other value, and its schema requires a value in the configuration.
func ssmPlaintextType(kind string) bool {
	return kind == string(ssmtypes.ParameterTypeString) || kind == string(ssmtypes.ParameterTypeStringList)
}

func (g *SsmGenerator) addDocuments(svc *ssmSDKReader) error {
	p := ssm.NewListDocumentsPaginator(svc, &ssm.ListDocumentsInput{
		Filters: []ssmtypes.DocumentKeyValuesFilter{
			{
				Key:    aws.String("Owner"),
				Values: []string{"Self"},
			},
		},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, document := range page.DocumentIdentifiers {
			name := StringValue(document.Name)
			if name == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				name,
				name,
				"aws_ssm_document",
				"aws",
				map[string]string{
					"name": name,
				},
				ssmAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *SsmGenerator) addAssociations(svc *ssmSDKReader) error {
	p := ssm.NewListAssociationsPaginator(svc, &ssm.ListAssociationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, association := range page.Associations {
			associationID := StringValue(association.AssociationId)
			if associationID == "" {
				continue
			}
			documentName := StringValue(association.Name)
			g.Resources = append(g.Resources, terraformutils.NewResource(
				associationID,
				ssmResourceName("association", StringValue(association.AssociationName), documentName, associationID),
				"aws_ssm_association",
				"aws",
				map[string]string{
					"association_id": associationID,
					"name":           documentName,
				},
				ssmAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *SsmGenerator) addMaintenanceWindows(svc *ssmSDKReader) error {
	p := ssm.NewDescribeMaintenanceWindowsPaginator(svc, &ssm.DescribeMaintenanceWindowsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, window := range page.WindowIdentities {
			windowID := StringValue(window.WindowId)
			if windowID == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				windowID,
				ssmResourceName(StringValue(window.Name), windowID),
				"aws_ssm_maintenance_window",
				"aws",
				map[string]string{
					"name": StringValue(window.Name),
				},
				ssmAllowEmptyValues,
				map[string]interface{}{},
			))
			if err := g.loadOptional(fmt.Sprintf("AWS SSM maintenance window targets for %q", windowID), func() error { return g.addMaintenanceWindowTargets(svc, windowID) }, "aws_ssm_maintenance_window_target"); err != nil {
				return err
			}
			if err := g.loadOptional(fmt.Sprintf("AWS SSM maintenance window tasks for %q", windowID), func() error { return g.addMaintenanceWindowTasks(svc, windowID) }, "aws_ssm_maintenance_window_task"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *SsmGenerator) addMaintenanceWindowTargets(svc *ssmSDKReader, windowID string) error {
	p := ssm.NewDescribeMaintenanceWindowTargetsPaginator(svc, &ssm.DescribeMaintenanceWindowTargetsInput{
		WindowId: aws.String(windowID),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, target := range page.Targets {
			resource, ok := newSsmMaintenanceWindowTargetResource(windowID, target)
			if !ok {
				continue
			}
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func newSsmMaintenanceWindowTargetResource(windowID string, target ssmtypes.MaintenanceWindowTarget) (terraformutils.Resource, bool) {
	targetID := StringValue(target.WindowTargetId)
	if windowID == "" || targetID == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		targetID,
		ssmResourceName(windowID, StringValue(target.Name), targetID),
		"aws_ssm_maintenance_window_target",
		"aws",
		map[string]string{
			"window_id": windowID,
		},
		ssmAllowEmptyValues,
		map[string]interface{}{},
	)
	setSSMImportID(&resource, ssmImportID(windowID, targetID))
	return resource, true
}

func (g *SsmGenerator) addMaintenanceWindowTasks(svc *ssmSDKReader, windowID string) error {
	p := ssm.NewDescribeMaintenanceWindowTasksPaginator(svc, &ssm.DescribeMaintenanceWindowTasksInput{
		WindowId: aws.String(windowID),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, task := range page.Tasks {
			resource, ok := newSsmMaintenanceWindowTaskResource(windowID, task)
			if !ok {
				continue
			}
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func newSsmMaintenanceWindowTaskResource(windowID string, task ssmtypes.MaintenanceWindowTask) (terraformutils.Resource, bool) {
	taskID := StringValue(task.WindowTaskId)
	if windowID == "" || taskID == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		taskID,
		ssmResourceName(windowID, StringValue(task.Name), taskID),
		"aws_ssm_maintenance_window_task",
		"aws",
		map[string]string{
			"window_id": windowID,
		},
		ssmAllowEmptyValues,
		map[string]interface{}{},
	)
	setSSMImportID(&resource, ssmImportID(windowID, taskID))
	return resource, true
}

func (g *SsmGenerator) addPatchBaselines(svc *ssmSDKReader) error {
	p := ssm.NewDescribePatchBaselinesPaginator(svc, &ssm.DescribePatchBaselinesInput{
		Filters: []ssmtypes.PatchOrchestratorFilter{
			{
				Key:    aws.String("OWNER"),
				Values: []string{"Self"},
			},
		},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, baseline := range page.BaselineIdentities {
			baselineID := StringValue(baseline.BaselineId)
			if baselineID == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				baselineID,
				ssmResourceName(StringValue(baseline.BaselineName), baselineID),
				"aws_ssm_patch_baseline",
				"aws",
				map[string]string{
					"name": baselineName(baseline),
				},
				ssmAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *SsmGenerator) addDefaultPatchBaselines(svc *ssmSDKReader) error {
	for _, operatingSystem := range ssmtypes.OperatingSystem("").Values() {
		output, err := svc.GetDefaultPatchBaseline(context.TODO(), &ssm.GetDefaultPatchBaselineInput{
			OperatingSystem: operatingSystem,
		})
		if err != nil {
			if err := g.skipOptional(fmt.Sprintf("AWS SSM default patch baseline for %q", operatingSystem), err, "aws_ssm_default_patch_baseline"); err != nil {
				return err
			}
			continue
		}
		baselineID := StringValue(output.BaselineId)
		if baselineID == "" {
			continue
		}
		outputOperatingSystem := string(output.OperatingSystem)
		if outputOperatingSystem == "" {
			outputOperatingSystem = string(operatingSystem)
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			outputOperatingSystem,
			ssmResourceName("default", outputOperatingSystem, baselineID),
			"aws_ssm_default_patch_baseline",
			"aws",
			map[string]string{
				"baseline_id":      baselineID,
				"operating_system": outputOperatingSystem,
			},
			ssmAllowEmptyValues,
			map[string]interface{}{},
		))
	}
	return nil
}

func (g *SsmGenerator) addPatchGroups(svc *ssmSDKReader) error {
	p := ssm.NewDescribePatchGroupsPaginator(svc, &ssm.DescribePatchGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, patchGroup := range page.Mappings {
			name := StringValue(patchGroup.PatchGroup)
			baselineID := patchGroupBaselineID(patchGroup)
			if name == "" || baselineID == "" {
				continue
			}
			importID := ssmPatchGroupImportID(name, baselineID)
			g.Resources = append(g.Resources, terraformutils.NewResource(
				importID,
				ssmResourceName(name, baselineID),
				"aws_ssm_patch_group",
				"aws",
				map[string]string{
					"baseline_id": baselineID,
					"patch_group": name,
				},
				ssmAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *SsmGenerator) addResourceDataSyncs(svc *ssmSDKReader) error {
	p := ssm.NewListResourceDataSyncPaginator(svc, &ssm.ListResourceDataSyncInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, sync := range page.ResourceDataSyncItems {
			name := StringValue(sync.SyncName)
			if name == "" || !ssmResourceDataSyncImportable(sync) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				name,
				name,
				"aws_ssm_resource_data_sync",
				"aws",
				ssmAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *SsmGenerator) addActivations(svc *ssmSDKReader) error {
	p := ssm.NewDescribeActivationsPaginator(svc, &ssm.DescribeActivationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, activation := range page.ActivationList {
			activationID := StringValue(activation.ActivationId)
			if activationID == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				activationID,
				ssmResourceName(StringValue(activation.DefaultInstanceName), activationID),
				"aws_ssm_activation",
				"aws",
				map[string]string{
					"name": StringValue(activation.DefaultInstanceName),
				},
				ssmAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *SsmGenerator) addServiceSettings(svc *ssmSDKReader) error {
	for _, settingID := range ssmServiceSettingIDs {
		output, err := svc.GetServiceSetting(context.TODO(), &ssm.GetServiceSettingInput{
			SettingId: aws.String(settingID),
		})
		if err != nil {
			if ssmServiceSettingMissing(err) {
				continue
			}
			if err := g.skipOptional(fmt.Sprintf("AWS SSM service setting %q", settingID), err, "aws_ssm_service_setting"); err != nil {
				return err
			}
			continue
		}
		setting := output.ServiceSetting
		if !ssmServiceSettingImportable(setting) {
			continue
		}
		importID := ssmServiceSettingImportID(setting, settingID)
		g.Resources = append(g.Resources, terraformutils.NewResource(
			importID,
			ssmResourceName("service_setting", settingID),
			"aws_ssm_service_setting",
			"aws",
			map[string]string{
				"setting_id": importID,
			},
			ssmAllowEmptyValues,
			map[string]interface{}{},
		))
	}
	return nil
}

func (g *SsmGenerator) loadOptionalResources(loaders []ssmOptionalResourceLoader) error {
	for _, loader := range loaders {
		if err := g.loadOptional("AWS SSM "+loader.name, loader.load, loader.types...); err != nil {
			return err
		}
	}
	return nil
}

func (g *SsmGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	for i, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_ssm_maintenance_window_target", "aws_ssm_maintenance_window_task":
			g.linkResourceByID(i, "window_id", "aws_ssm_maintenance_window", "id")
		case "aws_ssm_patch_group", "aws_ssm_default_patch_baseline":
			g.linkResourceByID(i, "baseline_id", "aws_ssm_patch_baseline", "id")
		}
	}
	return nil
}

func (g *SsmGenerator) linkResourceByID(index int, fieldName, resourceType, outputField string) {
	value, ok := g.Resources[index].Item[fieldName].(string)
	if !ok || value == "" {
		return
	}
	for _, candidate := range g.Resources {
		if candidate.InstanceInfo.Type != resourceType || candidate.InstanceState.ID != value {
			continue
		}
		g.Resources[index].Item[fieldName] = fmt.Sprintf("$"+"{%s.%s.%s}", resourceType, candidate.ResourceName, outputField)
		return
	}
}

func ssmImportID(parts ...string) string {
	return strings.Join(parts, "/")
}

func setSSMImportID(resource *terraformutils.Resource, importID string) {
	if resource == nil || resource.InstanceState == nil || importID == "" {
		return
	}
	if resource.InstanceState.Meta == nil {
		resource.InstanceState.Meta = map[string]interface{}{}
	}
	resource.InstanceState.Meta["import_id"] = importID
}

func ssmInitialIDFilterMatchesResource(filter terraformutils.ResourceFilter, resource terraformutils.Resource) bool {
	if filter.Filter(resource) {
		return true
	}
	if resource.InstanceInfo == nil || resource.InstanceState == nil {
		return false
	}
	switch resource.InstanceInfo.Type {
	case "aws_ssm_maintenance_window_target", "aws_ssm_maintenance_window_task":
	default:
		return false
	}
	importID, ok := resource.InstanceState.Meta["import_id"].(string)
	if !ok || importID == "" {
		return false
	}
	for _, acceptableValue := range filter.AcceptableValues {
		if acceptableValue == importID {
			return true
		}
	}
	return false
}

func ssmPatchGroupImportID(patchGroup, baselineID string) string {
	return fmt.Sprintf("%s,%s", patchGroup, baselineID)
}

func ssmResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "ssm_resource"
	}
	return strings.Join(cleanParts, "_")
}

func baselineName(baseline ssmtypes.PatchBaselineIdentity) string {
	name := StringValue(baseline.BaselineName)
	if name != "" {
		return name
	}
	return StringValue(baseline.BaselineId)
}

func patchGroupBaselineID(patchGroup ssmtypes.PatchGroupPatchBaselineMapping) string {
	if patchGroup.BaselineIdentity == nil {
		return ""
	}
	return StringValue(patchGroup.BaselineIdentity.BaselineId)
}

func ssmResourceDataSyncImportable(sync ssmtypes.ResourceDataSyncItem) bool {
	return sync.S3Destination != nil || StringValue(sync.SyncType) == "SyncToDestination"
}

func ssmServiceSettingImportID(setting *ssmtypes.ServiceSetting, fallback string) string {
	if setting == nil {
		return fallback
	}
	arn := StringValue(setting.ARN)
	if arn != "" {
		return arn
	}
	return fallback
}

func ssmServiceSettingImportable(setting *ssmtypes.ServiceSetting) bool {
	if setting == nil {
		return false
	}
	status := StringValue(setting.Status)
	return status == "Customized" || status == "PendingUpdate"
}

func ssmServiceSettingMissing(err error) bool {
	var notFound *ssmtypes.ServiceSettingNotFound
	return errors.As(err, &notFound)
}
