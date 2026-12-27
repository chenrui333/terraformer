// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/workspaces"
	"github.com/aws/aws-sdk-go-v2/service/workspaces/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var workspacesAllowEmptyValues = []string{"tags."}

type WorkspacesGenerator struct {
	AWSService
}

func (g *WorkspacesGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*workspacesSDKReader)(workspaces.NewFromConfig(config))
	if err := g.loadDirectories(svc); err != nil {
		return err
	}
	if err := g.loadWorkspaces(svc); err != nil {
		return err
	}
	if err := g.loadWorkspacesIPGroup(svc); err != nil {
		return err
	}
	return nil
}

// loadDirectories lists the registered directories themselves. A pool
// directory, or one without a WorkSpace yet, does not occur in the list of
// WorkSpaces.
func (g *WorkspacesGenerator) loadDirectories(svc *workspacesSDKReader) error {
	seen := awsPageTokens{}
	p := workspaces.NewDescribeWorkspaceDirectoriesPaginator(svc, &workspaces.DescribeWorkspaceDirectoriesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeWorkspaceDirectories", page.NextToken, false); err != nil {
			return err
		}
		for _, directory := range page.Directories {
			id := StringValue(directory.DirectoryId)
			if directory.State == types.WorkspaceDirectoryStateDeregistering || directory.State == types.WorkspaceDirectoryStateDeregistered {
				if err := g.skipResource(importreport.ReasonDeleted, "workspaces_directory", id, "its state is "+string(directory.State)); err != nil {
					return err
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_workspaces_directory",
				"aws",
				workspacesAllowEmptyValues))
		}
	}
	return nil
}

// The provider reads these arguments for every directory, but does not accept
// them for a pool directory. Both are computed, so leaving them out plans no change.
func (g *WorkspacesGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "aws_workspaces_directory" && r.Item["workspace_type"] == string(types.WorkspaceTypePools) {
			delete(r.Item, "directory_id")
			delete(r.Item, "self_service_permissions")
		}
	}
	return nil
}

func (g *WorkspacesGenerator) loadWorkspaces(svc *workspacesSDKReader) error {
	seen := awsPageTokens{}
	p := workspaces.NewDescribeWorkspacesPaginator(svc, &workspaces.DescribeWorkspacesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeWorkspaces", page.NextToken, false); err != nil {
			return err
		}
		for _, workspace := range page.Workspaces {
			workspaceID := StringValue(workspace.WorkspaceId)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				workspaceID,
				workspaceID,
				"aws_workspaces_workspace",
				"aws",
				workspacesAllowEmptyValues))
		}
	}
	return nil
}

func (g *WorkspacesGenerator) loadWorkspacesIPGroup(svc *workspacesSDKReader) error {
	var nextToken *string
	seen := awsPageTokens{}
	for {
		response, err := svc.DescribeIpGroups(context.TODO(), &workspaces.DescribeIpGroupsInput{NextToken: nextToken})
		if err != nil {
			return err
		}
		if err := seen.check("DescribeIpGroups", response.NextToken, false); err != nil {
			return err
		}
		for _, ipGroup := range response.Result {
			groupID := StringValue(ipGroup.GroupId)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				groupID,
				groupID,
				"aws_workspaces_ip_group",
				"aws",
				workspacesAllowEmptyValues))
		}
		nextToken = response.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}
