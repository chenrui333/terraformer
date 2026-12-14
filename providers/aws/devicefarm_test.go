// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	devicefarmtypes "github.com/aws/aws-sdk-go-v2/service/devicefarm/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestNewDeviceFarmProjectResource(t *testing.T) {
	arn := "arn:aws:devicefarm:us-west-2:123456789012:project:11111111-2222-3333-4444-555555555555"
	resource, ok := newDeviceFarmProjectResource(devicefarmtypes.Project{
		Arn:  aws.String(arn),
		Name: aws.String("core"),
	})
	assertDeviceFarmResource(t, resource, ok, arn, deviceFarmResourceName("project", "core", arn), deviceFarmProjectResourceType)

	if _, ok := newDeviceFarmProjectResource(devicefarmtypes.Project{}); ok {
		t.Fatal("project with empty ARN should be skipped")
	}
}

func TestNewDeviceFarmChildResources(t *testing.T) {
	tests := []struct {
		name      string
		resource  terraformutils.Resource
		ok        bool
		wantID    string
		wantType  string
		wantName  string
		skipEmpty bool
	}{
		{
			name: "device pool",
			resource: mustDeviceFarmResource(newDeviceFarmDevicePoolResource(devicefarmtypes.DevicePool{
				Arn:  aws.String("arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-id/device-pool-id"),
				Name: aws.String("phones"),
				Type: devicefarmtypes.DevicePoolTypePrivate,
			})),
			ok:       true,
			wantID:   "arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-id/device-pool-id",
			wantType: deviceFarmDevicePoolResourceType,
			wantName: deviceFarmResourceName("device-pool", "phones", "arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-id/device-pool-id"),
		},
		{
			name: "network profile",
			resource: mustDeviceFarmResource(newDeviceFarmNetworkProfileResource(devicefarmtypes.NetworkProfile{
				Arn:  aws.String("arn:aws:devicefarm:us-west-2:123456789012:networkprofile:project-id/profile-id"),
				Name: aws.String("office-wifi"),
				Type: devicefarmtypes.NetworkProfileTypePrivate,
			})),
			ok:       true,
			wantID:   "arn:aws:devicefarm:us-west-2:123456789012:networkprofile:project-id/profile-id",
			wantType: deviceFarmNetworkProfileResourceType,
			wantName: deviceFarmResourceName("network-profile", "office-wifi", "arn:aws:devicefarm:us-west-2:123456789012:networkprofile:project-id/profile-id"),
		},
		{
			name: "test grid project",
			resource: mustDeviceFarmResource(newDeviceFarmTestGridProjectResource(devicefarmtypes.TestGridProject{
				Arn:  aws.String("arn:aws:devicefarm:us-west-2:123456789012:testgrid-project:grid-id"),
				Name: aws.String("browser-grid"),
			})),
			ok:       true,
			wantID:   "arn:aws:devicefarm:us-west-2:123456789012:testgrid-project:grid-id",
			wantType: deviceFarmTestGridProjectResourceType,
			wantName: deviceFarmResourceName("test-grid-project", "browser-grid", "arn:aws:devicefarm:us-west-2:123456789012:testgrid-project:grid-id"),
		},
		{
			name: "upload",
			resource: mustDeviceFarmResource(newDeviceFarmUploadResource(devicefarmtypes.Upload{
				Arn:      aws.String("arn:aws:devicefarm:us-west-2:123456789012:upload:project-id/upload-id"),
				Name:     aws.String("app.apk"),
				Category: devicefarmtypes.UploadCategoryPrivate,
			})),
			ok:       true,
			wantID:   "arn:aws:devicefarm:us-west-2:123456789012:upload:project-id/upload-id",
			wantType: deviceFarmUploadResourceType,
			wantName: deviceFarmResourceName("upload", "app.apk", "arn:aws:devicefarm:us-west-2:123456789012:upload:project-id/upload-id"),
		},
		{
			name: "instance profile",
			resource: mustDeviceFarmResource(newDeviceFarmInstanceProfileResource(devicefarmtypes.InstanceProfile{
				Arn:  aws.String("arn:aws:devicefarm:us-west-2:123456789012:instanceprofile:profile-id"),
				Name: aws.String("private-devices"),
			})),
			ok:       true,
			wantID:   "arn:aws:devicefarm:us-west-2:123456789012:instanceprofile:profile-id",
			wantType: deviceFarmInstanceProfileResourceType,
			wantName: deviceFarmResourceName("instance-profile", "private-devices", "arn:aws:devicefarm:us-west-2:123456789012:instanceprofile:profile-id"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertDeviceFarmResource(t, tt.resource, tt.ok, tt.wantID, tt.wantName, tt.wantType)
		})
	}
}

func TestDeviceFarmSkipsUnsafeOrEmptyIdentifiers(t *testing.T) {
	if _, ok := newDeviceFarmDevicePoolResource(devicefarmtypes.DevicePool{
		Arn:  aws.String("arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-id/curated"),
		Name: aws.String("curated"),
		Type: devicefarmtypes.DevicePoolTypeCurated,
	}); ok {
		t.Fatal("curated device pool should be skipped")
	}

	if _, ok := newDeviceFarmNetworkProfileResource(devicefarmtypes.NetworkProfile{
		Arn:  aws.String("arn:aws:devicefarm:us-west-2:123456789012:networkprofile:project-id/curated"),
		Name: aws.String("curated"),
		Type: devicefarmtypes.NetworkProfileTypeCurated,
	}); ok {
		t.Fatal("curated network profile should be skipped")
	}

	if _, ok := newDeviceFarmUploadResource(devicefarmtypes.Upload{
		Arn:      aws.String("arn:aws:devicefarm:us-west-2:123456789012:upload:project-id/curated"),
		Name:     aws.String("curated"),
		Category: devicefarmtypes.UploadCategoryCurated,
	}); ok {
		t.Fatal("curated upload should be skipped")
	}

	if _, ok := newDeviceFarmInstanceProfileResource(devicefarmtypes.InstanceProfile{Name: aws.String("missing-arn")}); ok {
		t.Fatal("instance profile with empty ARN should be skipped")
	}
}

func TestDeviceFarmARNImportID(t *testing.T) {
	arn := "arn:aws:devicefarm:us-west-2:123456789012:project:project-id"
	if got := deviceFarmARNImportID(arn); got != arn {
		t.Fatalf("Device Farm import ID = %q, want %q", got, arn)
	}
}

func TestDeviceFarmProjectIDFilterIncludesProjectScopedChildParents(t *testing.T) {
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{
		"devicefarm_project='arn:aws:devicefarm:us-west-2:123456789012:project:project-parent'",
		"devicefarm_device_pool='arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-child/device-pool-id'",
		"devicefarm_network_profile='arn:aws:devicefarm:us-west-2:123456789012:networkprofile:project-network/profile-id'",
		"devicefarm_upload='arn:aws:devicefarm:us-west-2:123456789012:upload:project-upload/upload-id'",
	}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	filter := deviceFarmProjectIDFilter(service.Filter)
	for _, projectARN := range []string{
		"arn:aws:devicefarm:us-west-2:123456789012:project:project-parent",
		"arn:aws:devicefarm:us-west-2:123456789012:project:project-child",
		"arn:aws:devicefarm:us-west-2:123456789012:project:project-network",
		"arn:aws:devicefarm:us-west-2:123456789012:project:project-upload",
	} {
		if !awsIDFilterAllows(filter, projectARN) {
			t.Fatalf("Device Farm project filter should allow %q: %#v", projectARN, filter)
		}
	}
	if awsIDFilterAllows(filter, "arn:aws:devicefarm:us-west-2:123456789012:project:project-other") {
		t.Fatalf("Device Farm project filter allowed unrelated project: %#v", filter)
	}
}

func TestDeviceFarmProjectIDFilterAllowsAllForUnparseableChildID(t *testing.T) {
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{
		"devicefarm_project='arn:aws:devicefarm:us-west-2:123456789012:project:project-parent'",
		"devicefarm_device_pool=malformed",
	}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	filter := deviceFarmProjectIDFilter(service.Filter)
	if !awsIDFilterAllows(filter, "arn:aws:devicefarm:us-west-2:123456789012:project:project-other") {
		t.Fatalf("unparseable Device Farm child ID should disable project prefilter: %#v", filter)
	}
}

func TestDeviceFarmProjectIDFilterAllowsAllForChildAttributeFilters(t *testing.T) {
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{
		"devicefarm_upload='arn:aws:devicefarm:us-west-2:123456789012:upload:project-upload/upload-id'",
		"Type=devicefarm_device_pool;Name=name;Value=phones",
	}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	filter := deviceFarmProjectIDFilter(service.Filter)
	if !awsIDFilterAllows(filter, "arn:aws:devicefarm:us-west-2:123456789012:project:project-other") {
		t.Fatalf("Device Farm child attribute filters should disable project prefilter: %#v", filter)
	}
	if !deviceFarmShouldLoadDevicePools(service.Filter) || !deviceFarmShouldLoadUploads(service.Filter) {
		t.Fatal("Device Farm child filters should load each requested child family")
	}
}

func TestDeviceFarmProjectIDFilterAllowsAllForProjectAttributeFilters(t *testing.T) {
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{
		"Type=devicefarm_project;Name=name;Value=core",
		"devicefarm_device_pool='arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-child/device-pool-id'",
	}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	filter := deviceFarmProjectIDFilter(service.Filter)
	if !awsIDFilterAllows(filter, "arn:aws:devicefarm:us-west-2:123456789012:project:project-other") {
		t.Fatalf("Device Farm project attribute filters should disable project prefilter: %#v", filter)
	}
}

func TestDeviceFarmProjectIDFilterAllowsAllForGlobalAttributeFilters(t *testing.T) {
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{
		"Name=name;Value=core",
		"devicefarm_device_pool='arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-child/device-pool-id'",
	}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	filter := deviceFarmProjectIDFilter(service.Filter)
	if !awsIDFilterAllows(filter, "arn:aws:devicefarm:us-west-2:123456789012:project:project-other") {
		t.Fatalf("global Device Farm attribute filters should disable project prefilter: %#v", filter)
	}
}

func TestDeviceFarmTypedFiltersLoadOnlyRequestedFamilies(t *testing.T) {
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{
		"devicefarm_test_grid_project='arn:aws:devicefarm:us-west-2:123456789012:testgrid-project:grid-id'",
	}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	if deviceFarmShouldLoadProjects(service.Filter) {
		t.Fatal("test-grid-only filter should not load project-scoped Device Farm resources")
	}
	if !deviceFarmShouldLoadTestGridProjects(service.Filter) {
		t.Fatal("test-grid-only filter should load test grid projects")
	}
	if deviceFarmShouldLoadInstanceProfiles(service.Filter) {
		t.Fatal("test-grid-only filter should not load instance profiles")
	}
}

func TestDeviceFarmUploadsAreFilterOnly(t *testing.T) {
	if deviceFarmShouldLoadUploads(nil) {
		t.Fatal("default Device Farm discovery should not load upload artifacts")
	}

	globalService := terraformutils.Service{}
	if err := globalService.ParseFilters([]string{"Name=name;Value=app.apk"}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}
	if deviceFarmShouldLoadUploads(globalService.Filter) {
		t.Fatal("global filters should not load upload artifacts")
	}

	uploadService := terraformutils.Service{}
	if err := uploadService.ParseFilters([]string{"devicefarm_upload='arn:aws:devicefarm:us-west-2:123456789012:upload:project-id/upload-id'"}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}
	if !deviceFarmShouldLoadUploads(uploadService.Filter) {
		t.Fatal("upload-specific filters should load upload artifacts")
	}
}

func TestDeviceFarmTypedFiltersUseParentsOnlyForRequestedChildren(t *testing.T) {
	projectArn := "arn:aws:devicefarm:us-west-2:123456789012:project:project-child"
	devicePoolArn := "arn:aws:devicefarm:us-west-2:123456789012:devicepool:project-child/device-pool-id"
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{"devicefarm_device_pool='" + devicePoolArn + "'"}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	if !deviceFarmShouldLoadProjects(service.Filter) {
		t.Fatal("device-pool filter should scan parent projects")
	}
	if !deviceFarmShouldLoadDevicePools(service.Filter) {
		t.Fatal("device-pool filter should load device pools")
	}
	if deviceFarmShouldLoadNetworkProfiles(service.Filter) || deviceFarmShouldLoadUploads(service.Filter) {
		t.Fatal("device-pool filter should not load sibling project-scoped families")
	}
	if deviceFarmShouldEmitProject(service.Filter, projectArn) {
		t.Fatal("device-pool-only filter should not emit parent project resources")
	}
	if !awsIDFilterAllows(deviceFarmProjectIDFilter(service.Filter), projectArn) {
		t.Fatalf("device-pool filter should prefilter to parent project %q", projectArn)
	}
}

func TestDeviceFarmProjectTypedFilterDoesNotLoadChildren(t *testing.T) {
	projectArn := "arn:aws:devicefarm:us-west-2:123456789012:project:project-parent"
	service := terraformutils.Service{}
	if err := service.ParseFilters([]string{"devicefarm_project='" + projectArn + "'"}); err != nil {
		t.Fatalf("ParseFilters() error = %v", err)
	}

	if !deviceFarmShouldLoadProjects(service.Filter) {
		t.Fatal("project filter should load projects")
	}
	if !deviceFarmShouldEmitProject(service.Filter, projectArn) {
		t.Fatal("project filter should emit matching project")
	}
	if deviceFarmShouldEmitProject(service.Filter, "arn:aws:devicefarm:us-west-2:123456789012:project:project-other") {
		t.Fatal("project filter should not emit unrelated projects")
	}
	if deviceFarmShouldLoadDevicePools(service.Filter) || deviceFarmShouldLoadNetworkProfiles(service.Filter) || deviceFarmShouldLoadUploads(service.Filter) {
		t.Fatal("project-only filter should not load project child families")
	}
}

func TestDeviceFarmResourceNamesPreserveSegmentBoundaries(t *testing.T) {
	left := terraformutils.TfSanitize(deviceFarmResourceName("device-pool", "a/b_c"))
	right := terraformutils.TfSanitize(deviceFarmResourceName("device", "pool/a_b_c"))
	if left == right {
		t.Fatalf("Device Farm resource names collide: %q", left)
	}
}

func mustDeviceFarmResource(resource terraformutils.Resource, ok bool) terraformutils.Resource {
	if !ok {
		panic("expected Device Farm resource")
	}
	return resource
}

func assertDeviceFarmResource(t *testing.T, resource terraformutils.Resource, ok bool, wantID, wantName, wantType string) {
	t.Helper()
	if !ok {
		t.Fatal("resource was skipped")
	}
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("resource ID = %q, want %q", got, wantID)
	}
	if got := resource.ResourceName; got != terraformutils.TfSanitize(wantName) {
		t.Fatalf("resource name = %q, want %q", got, terraformutils.TfSanitize(wantName))
	}
	if got := resource.InstanceInfo.Type; got != wantType {
		t.Fatalf("resource type = %q, want %q", got, wantType)
	}
}
