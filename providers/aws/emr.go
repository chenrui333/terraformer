// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"log"
	"slices"

	"github.com/aws/aws-sdk-go-v2/service/emr"
	"github.com/aws/aws-sdk-go-v2/service/emr/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var emrAllowEmptyValues = []string{"tags."}

type EmrGenerator struct {
	AWSService
}

func (g *EmrGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	client := (*emrSDKReader)(emr.NewFromConfig(config))

	err := g.addClusters(client)
	if err != nil {
		return err
	}
	err = g.addSecurityConfigurations(client)
	return err
}

// Clusters can share a name.
func (g *EmrGenerator) PostRefreshCleanup() {
	g.Service.PostRefreshCleanup()
	resolveAWSAddressCollisions(g.Resources)
}

// PostConvertHook warns about a fleet, whose size managed scaling can change. The
// provider would then replace the cluster, and the size cannot be left out alone.
func (g *EmrGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.Item["core_instance_fleet"] != nil {
			log.Printf("[WARN] aws_emr_cluster %s: if it has managed scaling, add lifecycle { ignore_changes = [core_instance_fleet] }, or a resized fleet replaces the cluster", r.InstanceState.ID)
		}
	}
	return nil
}

func (g *EmrGenerator) addClusters(client *emrSDKReader) error {
	live := []types.ClusterState{
		types.ClusterStateStarting, types.ClusterStateBootstrapping, types.ClusterStateRunning, types.ClusterStateWaiting,
	}
	// EMR keeps listing ended clusters, which the provider cannot read. Ask for
	// them only to explain why a selected cluster cannot be imported.
	input := &emr.ListClustersInput{ClusterStates: live}
	if g.selectsID("emr_cluster") {
		input.ClusterStates = nil
	}
	seen := awsPageTokens{}
	p := emr.NewListClustersPaginator(client, input)
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListClusters", page.Marker, false); err != nil {
			return err
		}
		for _, cluster := range page.Clusters {
			if cluster.Status != nil && !slices.Contains(live, cluster.Status.State) {
				if err := g.skipResource(importreport.ReasonDeleted, "emr_cluster", *cluster.Id, "its state is "+string(cluster.Status.State)); err != nil {
					return err
				}
				continue
			}
			r := terraformutils.NewSimpleResource(
				*cluster.Id,
				*cluster.Name,
				"aws_emr_cluster",
				"aws",
				emrAllowEmptyValues,
			)
			// The provider reads every step that ran so far, and a new one would
			// replace the cluster.
			r.IgnoreKeys = append(r.IgnoreKeys, "^step\\.(.*)")
			g.Resources = append(g.Resources, r)
		}
	}
	return nil
}

func (g *EmrGenerator) addSecurityConfigurations(client *emrSDKReader) error {
	seen := awsPageTokens{}
	p := emr.NewListSecurityConfigurationsPaginator(client, &emr.ListSecurityConfigurationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListSecurityConfigurations", page.Marker, false); err != nil {
			return err
		}
		for _, securityConfiguration := range page.SecurityConfigurations {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*securityConfiguration.Name,
				*securityConfiguration.Name,
				"aws_emr_security_configuration",
				"aws",
				emrAllowEmptyValues,
			))
		}
	}
	return nil
}
