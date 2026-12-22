// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestNewSchedulerScheduleGroupResource(t *testing.T) {
	tests := []struct {
		name      string
		groupName string
		wantOK    bool
		wantID    string
	}{
		{name: "custom group", groupName: "orders", wantOK: true, wantID: "orders"},
		{name: "default group skipped", groupName: defaultSchedulerScheduleGroupName, wantOK: false},
		{name: "empty group skipped", groupName: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource, ok := newSchedulerScheduleGroupResource(tt.groupName)
			if ok != tt.wantOK {
				t.Fatalf("newSchedulerScheduleGroupResource() ok = %t, want %t", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if resource.InstanceState.ID != tt.wantID {
				t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, tt.wantID)
			}
			if resource.InstanceInfo.Type != "aws_scheduler_schedule_group" {
				t.Fatalf("resource type = %q, want aws_scheduler_schedule_group", resource.InstanceInfo.Type)
			}
		})
	}
}

func TestNewSchedulerScheduleResource(t *testing.T) {
	tests := []struct {
		name         string
		groupName    string
		scheduleName string
		wantOK       bool
		wantID       string
	}{
		{name: "default group schedule", groupName: defaultSchedulerScheduleGroupName, scheduleName: "daily", wantOK: true, wantID: "default/daily"},
		{name: "custom group schedule", groupName: "orders", scheduleName: "daily", wantOK: true, wantID: "orders/daily"},
		{name: "empty group skipped", groupName: "", scheduleName: "daily", wantOK: false},
		{name: "empty schedule skipped", groupName: "orders", scheduleName: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource, ok := newSchedulerScheduleResource(tt.groupName, tt.scheduleName)
			if ok != tt.wantOK {
				t.Fatalf("newSchedulerScheduleResource() ok = %t, want %t", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if resource.InstanceState.ID != tt.wantID {
				t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, tt.wantID)
			}
			if resource.InstanceInfo.Type != "aws_scheduler_schedule" {
				t.Fatalf("resource type = %q, want aws_scheduler_schedule", resource.InstanceInfo.Type)
			}
		})
	}
}

func TestSchedulerScheduleResourceNamesPreserveParentScope(t *testing.T) {
	resourceA, ok := newSchedulerScheduleResource("a-002F-b", "c")
	if !ok {
		t.Fatal("newSchedulerScheduleResource() should create resourceA")
	}
	resourceB, ok := newSchedulerScheduleResource("a", "b-002F-c")
	if !ok {
		t.Fatal("newSchedulerScheduleResource() should create resourceB")
	}
	if resourceA.ResourceName == resourceB.ResourceName {
		t.Fatalf("resource names collide: %q", resourceA.ResourceName)
	}
	if resourceA.InstanceState.ID != "a-002F-b/c" {
		t.Fatalf("resourceA ID = %q, want a-002F-b/c", resourceA.InstanceState.ID)
	}
	if resourceB.InstanceState.ID != "a/b-002F-c" {
		t.Fatalf("resourceB ID = %q, want a/b-002F-c", resourceB.InstanceState.ID)
	}
}

func TestSchedulerInitialCleanupHonorsTypedFilters(t *testing.T) {
	group, ok := newSchedulerScheduleGroupResource("orders")
	if !ok {
		t.Fatal("newSchedulerScheduleGroupResource() should create group")
	}
	schedule, ok := newSchedulerScheduleResource("orders", "daily")
	if !ok {
		t.Fatal("newSchedulerScheduleResource() should create schedule")
	}
	g := SchedulerGenerator{}
	g.Resources = []terraformutils.Resource{group, schedule}
	g.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      schedulerScheduleResourceType,
		FieldPath:        "id",
		AcceptableValues: []string{"orders/daily"},
	}}

	g.InitialCleanup()

	if len(g.Resources) != 1 {
		t.Fatalf("InitialCleanup() resources len = %d, want 1", len(g.Resources))
	}
	if got := g.Resources[0].InstanceInfo.Type; got != "aws_scheduler_schedule" {
		t.Fatalf("InitialCleanup() kept resource type = %q, want aws_scheduler_schedule", got)
	}
}

func TestSchedulerDiscoverySkipsDeletingGroupsAndRejectsTokenCycles(t *testing.T) {
	repeat := false
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/schedule-groups" {
			return sqsDiscoveryResponse(200, `{"ScheduleGroups":[{"Name":"old","State":"DELETING"},{"Name":"live","State":"ACTIVE"}]}`)
		}
		if repeat {
			return sqsDiscoveryResponse(200, `{"Schedules":[],"NextToken":"again"}`)
		}
		return sqsDiscoveryResponse(200, `{"Schedules":[{"GroupName":"old","Name":"a"},{"GroupName":"live","Name":"b"}]}`)
	})
	g := &SchedulerGenerator{AWSService: service}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "live" || g.Resources[1].InstanceState.ID != "live/b" {
		t.Fatalf("unexpected inventory: %#v", g.Resources)
	}
	repeat = true
	if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), "ListSchedules: repeated") {
		t.Fatalf("expected ListSchedules cycle error, got %v", err)
	}
}

func TestSchedulerPostConvertHookDropsUnsetWindow(t *testing.T) {
	schedule, _ := newSchedulerScheduleResource("default", "daily")
	window := map[string]interface{}{"mode": "OFF", "maximum_window_in_minutes": "0"}
	schedule.Item = map[string]interface{}{"flexible_time_window": []interface{}{window}}
	g := &SchedulerGenerator{}
	g.Resources = []terraformutils.Resource{schedule}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(window) != 1 || window["mode"] != "OFF" {
		t.Fatalf("invalid flexible window: %v", window)
	}
}
