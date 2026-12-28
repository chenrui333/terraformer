// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

// stackMembers holds the physical IDs of all stack resources in a region.
// CloudFormation did not always put its tags on every type, so an object
// without them can still belong to a stack.
type stackMembers map[string]bool

// physicalNames returns the forms in which a stack and a scan can name one
// object: a stack records an ARN, a name or a compound key by type.
func physicalNames(id string) [2]string {
	id = strings.ToLower(id)
	return [2]string{id, id[strings.LastIndexAny(id, "/:|")+1:]}
}

// contain prefers a false match over a missed one. Two objects of different
// types can share a name.
func (m stackMembers) contain(id string) bool {
	names := physicalNames(id)
	return m[names[0]] || m[names[1]]
}

// readStackMembers fails unless it read every resource of every stack.
func readStackMembers(ctx context.Context, cfg aws.Config) (stackMembers, error) {
	client := (*cloudformationSDKReader)(cloudformation.NewFromConfig(cfg))
	members := stackMembers{}
	seen := awsPageTokens{}
	stacks := cloudformation.NewListStacksPaginator(client, &cloudformation.ListStacksInput{})
	for stacks.HasMorePages() {
		page, err := stacks.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		if page.StackSummaries == nil {
			return nil, errors.New("incomplete list of CloudFormation stacks")
		}
		if err := seen.check("ListStacks", page.NextToken, false); err != nil {
			return nil, err
		}
		for i := range page.StackSummaries {
			stack := &page.StackSummaries[i]
			if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
				continue
			}
			if aws.ToString(stack.StackId) == "" || stack.StackStatus == "" {
				return nil, errors.New("incomplete list of CloudFormation stacks")
			}
			if err := members.read(ctx, client, stack.StackId); err != nil {
				return nil, err
			}
		}
	}
	return members, nil
}

func (m stackMembers) read(ctx context.Context, client *cloudformationSDKReader, stack *string) error {
	seen := awsPageTokens{}
	resources := cloudformation.NewListStackResourcesPaginator(client, &cloudformation.ListStackResourcesInput{StackName: stack})
	for resources.HasMorePages() {
		page, err := resources.NextPage(ctx)
		if err != nil {
			return err
		}
		if page.StackResourceSummaries == nil {
			return errors.New("incomplete list of CloudFormation stack resources")
		}
		if err := seen.check("ListStackResources", page.NextToken, false); err != nil {
			return err
		}
		for i := range page.StackResourceSummaries {
			r := &page.StackResourceSummaries[i]
			if r.ResourceStatus == cfntypes.ResourceStatusDeleteComplete || r.ResourceStatus == cfntypes.ResourceStatusDeleteSkipped {
				continue
			}
			id := aws.ToString(r.PhysicalResourceId)
			if id == "" {
				if r.ResourceStatus == cfntypes.ResourceStatusCreateFailed {
					continue // Never created.
				}
				// The object can already exist while its stack is created.
				return errors.New("a CloudFormation stack resource has no physical ID yet; scan again after the stack operation")
			}
			for _, name := range physicalNames(id) {
				m[name] = true
			}
		}
	}
	return nil
}
