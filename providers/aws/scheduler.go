// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedulertypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	defaultSchedulerScheduleGroupName  = "default"
	schedulerScheduleResourceType      = "scheduler_schedule"
	schedulerScheduleGroupResourceType = "scheduler_schedule_group"
)

var (
	schedulerAllowEmptyValues = []string{"tags."}
	schedulerResourceTypes    = []string{schedulerScheduleResourceType, schedulerScheduleGroupResourceType}
)

type SchedulerGenerator struct {
	AWSService
}

func (g *SchedulerGenerator) InitialCleanup() {
	if len(g.Filter) == 0 {
		return
	}
	filteredResources := []terraformutils.Resource{}
	for _, resource := range g.Resources {
		serviceName := strings.TrimPrefix(resource.InstanceInfo.Type, resource.Provider+"_")
		if g.hasTypedSchedulerFilter() && !g.hasTypedFilterFor(serviceName) && !g.hasUntypedIDFilter() {
			continue
		}
		allPredicatesTrue := true
		for _, filter := range g.Filter {
			if filter.FieldPath != "id" {
				continue
			}
			allPredicatesTrue = allPredicatesTrue && filter.Filter(resource)
		}
		if allPredicatesTrue && !terraformutils.ContainsResource(filteredResources, resource) {
			filteredResources = append(filteredResources, resource)
		}
	}
	g.Resources = filteredResources
}

func (g *SchedulerGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := scheduler.NewFromConfig(config)

	deleting, err := g.loadScheduleGroups(svc)
	if err != nil {
		return err
	}
	return g.loadSchedules(svc, deleting)
}

// Deleting a group also deletes its schedules, which stay listed meanwhile.
func (g *SchedulerGenerator) loadScheduleGroups(svc *scheduler.Client) (map[string]bool, error) {
	deleting := map[string]bool{}
	seen := awsPageTokens{}
	p := scheduler.NewListScheduleGroupsPaginator(svc, &scheduler.ListScheduleGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListScheduleGroups", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, group := range page.ScheduleGroups {
			if group.State == schedulertypes.ScheduleGroupStateDeleting {
				g.countUnready(false, schedulerScheduleGroupResourceType, StringValue(group.Name), importreport.ReasonDeleted)
				deleting[StringValue(group.Name)] = true
				continue
			}
			if resource, ok := newSchedulerScheduleGroupResource(StringValue(group.Name)); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return deleting, nil
}

func (g *SchedulerGenerator) loadSchedules(svc *scheduler.Client, deletingGroups map[string]bool) error {
	seen := awsPageTokens{}
	p := scheduler.NewListSchedulesPaginator(svc, &scheduler.ListSchedulesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListSchedules", page.NextToken, false); err != nil {
			return err
		}
		for _, schedule := range page.Schedules {
			if deletingGroups[StringValue(schedule.GroupName)] {
				continue
			}
			if resource, ok := newSchedulerScheduleResource(StringValue(schedule.GroupName), StringValue(schedule.Name)); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newSchedulerScheduleGroupResource(groupName string) (terraformutils.Resource, bool) {
	if groupName == "" || groupName == defaultSchedulerScheduleGroupName {
		return terraformutils.Resource{}, false
	}
	return newSchedulerResource(
		groupName,
		groupName,
		"aws_scheduler_schedule_group"), true
}

func newSchedulerResource(id, name, resourceType string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(id, name, resourceType, "aws", schedulerAllowEmptyValues)
	// Provider read derives a prefix from generated names, but accepts only name.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource
}

// Target input is an opaque body that can contain template markers.
func (g *SchedulerGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	for _, resource := range g.Resources {
		for _, window := range nestedBlocks(resource.Item, "flexible_time_window") {
			deleteZeroArguments(window, "maximum_window_in_minutes")
		}
	}
	return nil
}

func newSchedulerScheduleResource(groupName, scheduleName string) (terraformutils.Resource, bool) {
	if groupName == "" || scheduleName == "" {
		return terraformutils.Resource{}, false
	}
	resourceID := schedulerScheduleImportID(groupName, scheduleName)
	return newSchedulerResource(
		resourceID,
		schedulerScheduleResourceName(groupName, scheduleName),
		"aws_scheduler_schedule"), true
}

func schedulerScheduleImportID(groupName, scheduleName string) string {
	return groupName + "/" + scheduleName
}

func schedulerScheduleResourceName(groupName, scheduleName string) string {
	return fmt.Sprintf("group_%d_%s_schedule_%d_%s", len(groupName), groupName, len(scheduleName), scheduleName)
}

func (g *SchedulerGenerator) hasTypedSchedulerFilter() bool {
	for _, serviceName := range schedulerResourceTypes {
		if g.hasTypedFilterFor(serviceName) {
			return true
		}
	}
	return false
}

func (g *SchedulerGenerator) hasTypedFilterFor(serviceName string) bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == serviceName {
			return true
		}
	}
	return false
}

func (g *SchedulerGenerator) hasUntypedIDFilter() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == "" && filter.FieldPath == "id" {
			return true
		}
	}
	return false
}
