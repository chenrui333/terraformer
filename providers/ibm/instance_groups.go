// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"sort"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
	"golang.org/x/sync/errgroup"
)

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

func (g *InstanceGroupGenerator) handlePolicies(sess *vpcv1.VpcV1, instanceGroupID, instanceGroupManagerID string, policies, dependsOn []string) error {
	for _, instanceGroupManagerPolicyID := range policies {
		getInstanceGroupManagerPolicyOptions := vpcv1.GetInstanceGroupManagerPolicyOptions{
			ID:                     &instanceGroupManagerPolicyID,
			InstanceGroupID:        &instanceGroupID,
			InstanceGroupManagerID: &instanceGroupManagerID,
		}
		data, response, err := sess.GetInstanceGroupManagerPolicy(&getInstanceGroupManagerPolicyOptions)
		if err != nil {
			return fmt.Errorf("error getting InstanceGroup Manager Policy: %w\n%s", err, response)
		}
		instanceGroupManagerPolicy, ok := data.(*vpcv1.InstanceGroupManagerPolicy)
		if !ok {
			return fmt.Errorf("unexpected InstanceGroup Manager Policy type %T", data)
		}
		resourceMutex.Lock()
		g.Resources = append(g.Resources, g.loadInstanceGroupMangerPolicy(instanceGroupID,
			instanceGroupManagerID,
			instanceGroupManagerPolicyID,
			core.StringNilMapper(instanceGroupManagerPolicy.Name),
			dependsOn))
		resourceMutex.Unlock()
	}
	return nil
}

func getInstanceGroupManager(sess *vpcv1.VpcV1, instanceGroupID, instanceGroupManagerID string) (*vpcv1.InstanceGroupManager, error) {
	getInstanceGroupManagerOptions := vpcv1.GetInstanceGroupManagerOptions{
		ID:              &instanceGroupManagerID,
		InstanceGroupID: &instanceGroupID,
	}
	instanceGroupManagerIntf, response, err := sess.GetInstanceGroupManager(&getInstanceGroupManagerOptions)
	if err != nil {
		return nil, fmt.Errorf("error getting InstanceGroup Manager: %w\n%s", err, response)
	}
	instanceGroupManager, ok := instanceGroupManagerIntf.(*vpcv1.InstanceGroupManager)
	if !ok {
		return nil, fmt.Errorf("unexpected InstanceGroup Manager type %T", instanceGroupManagerIntf)
	}
	return instanceGroupManager, nil
}

func (g *InstanceGroupGenerator) handleManagers(sess *vpcv1.VpcV1, instanceGroupID string, managers, dependsOn []string) error {
	var policies errgroup.Group
	var managerErr error
	for _, instanceGroupManagerID := range managers {
		instanceGroupManager, err := getInstanceGroupManager(sess, instanceGroupID, instanceGroupManagerID)
		if err != nil {
			// Policy workers for earlier managers must still be joined below.
			managerErr = err
			break
		}
		managerResource := g.loadInstanceGroupManger(instanceGroupID, instanceGroupManagerID, core.StringNilMapper(instanceGroupManager.Name), dependsOn)
		resourceMutex.Lock()
		g.Resources = append(g.Resources, managerResource)
		resourceMutex.Unlock()

		policyIDs := make([]string, 0)

		for i := 0; i < len(instanceGroupManager.Policies); i++ {
			policyIDs = append(policyIDs, *(instanceGroupManager.Policies[i].ID))
		}
		dependsOn1 := makeDependsOn(dependsOn,
			parentID("ibm_is_instance_group_manager", managerResource.InstanceState.ID))
		policies.Go(func() error {
			return g.handlePolicies(sess, instanceGroupID, instanceGroupManagerID, policyIDs, dependsOn1)
		})
	}
	policiesErr := policies.Wait()
	if managerErr != nil {
		return managerErr
	}
	return policiesErr
}

func (g *InstanceGroupGenerator) handleInstanceGroups(sess *vpcv1.VpcV1) error {
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.InstanceGroup], error) {
		list, _, err := sess.ListInstanceGroups(&vpcv1.ListInstanceGroupsOptions{Start: start})
		if err != nil || list == nil {
			return page[vpcv1.InstanceGroup]{}, pageError(err)
		}
		return vpcPage(list.InstanceGroups, list.Next, list.TotalCount)
	}, func(item *vpcv1.InstanceGroup) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching InstanceGroups: %w", err)
	}

	var managers errgroup.Group

	for _, instanceGroup := range allrecs {
		var dependsOn []string
		dependsOn = append(dependsOn,
			parentID("ibm_is_instance_group", *instanceGroup.ID))
		instanceGroupID := *instanceGroup.ID
		resourceMutex.Lock()
		g.Resources = append(g.Resources, g.loadInstanceGroup(instanceGroupID, *instanceGroup.Name))
		resourceMutex.Unlock()
		managerIDs := make([]string, 0)
		for i := 0; i < len(instanceGroup.Managers); i++ {
			managerIDs = append(managerIDs, *(instanceGroup.Managers[i].ID))
		}
		managers.Go(func() error {
			return g.handleManagers(sess, instanceGroupID, managerIDs, dependsOn)
		})
	}
	if err := managers.Wait(); err != nil {
		return err
	}
	// Workers finish in arbitrary order. Resolve labels and dependencies in
	// parent/manager/policy ID order, independent of scheduling and pages.
	sort.Slice(g.Resources, func(i, j int) bool {
		return g.Resources[i].InstanceState.ID < g.Resources[j].InstanceState.ID
	})
	return g.finishInventory()
}

// InitResources ...
func (g *InstanceGroupGenerator) InitResources() error {
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}

	// Instantiate the service with an API key based IAM authenticator
	sess, err := vpcv1.NewVpcV1(&vpcv1.VpcV1Options{
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
		},
	})
	if err != nil {
		return err
	}

	return g.handleInstanceGroups(sess)
}
