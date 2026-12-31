// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/internal/parallel"
	"github.com/chenrui333/terraformer/terraformutils"
)

// Accounts can hold thousands of tools or instance groups. Read only a few
// details at once so that a large account does not exhaust its rate limit.
const maxParallelReads = 8

// InstanceGroupGenerator ...
type InstanceGroupGenerator struct {
	IBMService
}

func (g *InstanceGroupGenerator) loadInstanceGroup(instanceGroupID, instanceGroupName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		instanceGroupID,
		instanceGroupName,
		"ibm_is_instance_group",
		"ibm",
		[]string{})
	return resources
}

// instanceGroupChildLabel returns the resource label for a manager or policy.
// IBM VPC names allow only lowercase letters, digits, and hyphens, so the
// underscore keeps ID-based fallback labels disjoint from real display names.
func instanceGroupChildLabel(name, id string) string {
	if name == "" {
		return "id_" + id
	}
	return name
}

func (g *InstanceGroupGenerator) loadInstanceGroupManger(instanceGroupID, instanceGroupManagerID, managerName string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", instanceGroupID, instanceGroupManagerID),
		instanceGroupChildLabel(managerName, instanceGroupManagerID),
		"ibm_is_instance_group_manager",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g *InstanceGroupGenerator) loadInstanceGroupMangerPolicy(instanceGroupID, instanceGroupManagerID, policyID, policyName string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s", instanceGroupID, instanceGroupManagerID, policyID),
		instanceGroupChildLabel(policyName, policyID),
		"ibm_is_instance_group_manager_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

type instanceGroupManager struct {
	groupID, id string
	dependsOn   []string
	resource    terraformutils.Resource
	policyIDs   []string
}

type instanceGroupPolicy struct {
	manager *instanceGroupManager
	id      string
}

func (g *InstanceGroupGenerator) readPolicy(ctx context.Context, sess *vpcv1.VpcV1, policy instanceGroupPolicy) (terraformutils.Resource, error) {
	manager := policy.manager
	data, response, err := sess.GetInstanceGroupManagerPolicyWithContext(ctx, &vpcv1.GetInstanceGroupManagerPolicyOptions{
		ID:                     &policy.id,
		InstanceGroupID:        &manager.groupID,
		InstanceGroupManagerID: &manager.id,
	})
	if err != nil {
		return terraformutils.Resource{}, fmt.Errorf("error getting InstanceGroup Manager Policy: %w\n%s", err, response)
	}
	instanceGroupManagerPolicy, ok := data.(*vpcv1.InstanceGroupManagerPolicy)
	if !ok {
		return terraformutils.Resource{}, fmt.Errorf("unexpected InstanceGroup Manager Policy type %T", data)
	}
	return g.loadInstanceGroupMangerPolicy(manager.groupID, manager.id, policy.id, core.StringNilMapper(instanceGroupManagerPolicy.Name),
		makeDependsOn(manager.dependsOn, parentID("ibm_is_instance_group_manager", manager.resource.InstanceState.ID))), nil
}

func getInstanceGroupManager(ctx context.Context, sess *vpcv1.VpcV1, instanceGroupID, instanceGroupManagerID string) (*vpcv1.InstanceGroupManager, error) {
	getInstanceGroupManagerOptions := vpcv1.GetInstanceGroupManagerOptions{
		ID:              &instanceGroupManagerID,
		InstanceGroupID: &instanceGroupID,
	}
	instanceGroupManagerIntf, response, err := sess.GetInstanceGroupManagerWithContext(ctx, &getInstanceGroupManagerOptions)
	if err != nil {
		return nil, fmt.Errorf("error getting InstanceGroup Manager: %w\n%s", err, response)
	}
	instanceGroupManager, ok := instanceGroupManagerIntf.(*vpcv1.InstanceGroupManager)
	if !ok {
		return nil, fmt.Errorf("unexpected InstanceGroup Manager type %T", instanceGroupManagerIntf)
	}
	return instanceGroupManager, nil
}

func (g *InstanceGroupGenerator) readManager(ctx context.Context, sess *vpcv1.VpcV1, manager *instanceGroupManager) (*instanceGroupManager, error) {
	data, err := getInstanceGroupManager(ctx, sess, manager.groupID, manager.id)
	if err != nil {
		return nil, err
	}
	manager.resource = g.loadInstanceGroupManger(manager.groupID, manager.id, core.StringNilMapper(data.Name), manager.dependsOn)
	for _, policy := range data.Policies {
		manager.policyIDs = append(manager.policyIDs, *policy.ID)
	}
	return manager, nil
}

func (g *InstanceGroupGenerator) handleInstanceGroups(ctx context.Context, sess *vpcv1.VpcV1) error {
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.InstanceGroup], error) {
		list, _, err := sess.ListInstanceGroupsWithContext(ctx, &vpcv1.ListInstanceGroupsOptions{Start: start})
		if err != nil || list == nil {
			return page[vpcv1.InstanceGroup]{}, pageError(err)
		}
		return vpcPage(list.InstanceGroups, list.Next, list.TotalCount)
	}, func(item *vpcv1.InstanceGroup) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching InstanceGroups: %w", err)
	}

	var managers []*instanceGroupManager
	for _, instanceGroup := range allrecs {
		g.Resources = append(g.Resources, g.loadInstanceGroup(*instanceGroup.ID, *instanceGroup.Name))
		for _, manager := range instanceGroup.Managers {
			managers = append(managers, &instanceGroupManager{
				groupID: *instanceGroup.ID, id: *manager.ID,
				dependsOn: []string{parentID("ibm_is_instance_group", *instanceGroup.ID)},
			})
		}
	}
	managers, err = parallel.Each(ctx, maxParallelReads, managers, func(ctx context.Context, manager *instanceGroupManager) (*instanceGroupManager, error) {
		return g.readManager(ctx, sess, manager)
	})
	if err != nil {
		return err
	}
	var policyRefs []instanceGroupPolicy
	for _, manager := range managers {
		g.Resources = append(g.Resources, manager.resource)
		for _, id := range manager.policyIDs {
			policyRefs = append(policyRefs, instanceGroupPolicy{manager, id})
		}
	}
	policies, err := parallel.Each(ctx, maxParallelReads, policyRefs, func(ctx context.Context, policy instanceGroupPolicy) (terraformutils.Resource, error) {
		return g.readPolicy(ctx, sess, policy)
	})
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, policies...)
	// Resolve labels and dependencies in parent/manager/policy ID order,
	// independent of pages.
	sort.Slice(g.Resources, func(i, j int) bool {
		return g.Resources[i].InstanceState.ID < g.Resources[j].InstanceState.ID
	})
	return g.finishInventory()
}

// InitResources ...
func (g *InstanceGroupGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *InstanceGroupGenerator) InitResourcesContext(ctx context.Context) error {
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}
	sess, err := newVPCClient(apiKey, g.Args["region"].(string))
	if err != nil {
		return err
	}
	return g.handleInstanceGroups(ctx, sess)
}
