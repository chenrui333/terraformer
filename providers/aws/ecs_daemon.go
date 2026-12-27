// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func (g *EcsGenerator) addECSFilteredDaemon(svc *ecsSDKReader, id, region, account string, clusters map[string]bool) error {
	parsed, err := arn.Parse(id)
	path, ok := strings.CutPrefix(parsed.Resource, "daemon/")
	cluster, name, found := strings.Cut(path, "/")
	if err != nil || parsed.Service != "ecs" || !ok || !found || cluster == "" || name == "" || strings.Contains(name, "/") {
		return importreport.Guidance("expected an ECS daemon ARN ending in daemon/<cluster>/<name>")
	}
	if parsed.Region != region || parsed.AccountID != account {
		return nil
	}
	parsed.Resource = "cluster/" + cluster
	clusterARN := parsed.String()
	if !awsIDFilterAllows(clusters, clusterARN) {
		return nil
	}
	return g.addECSDaemon(svc, ecsClusterReference{arn: clusterARN, name: cluster}, id)
}

func (g *EcsGenerator) addECSDaemons(svc *ecsSDKReader, cluster ecsClusterReference, names map[string]bool) error {
	// ListDaemons defaults to the default cluster and has no SDK paginator.
	input := &ecs.ListDaemonsInput{ClusterArn: &cluster.arn}
	seen := awsPageTokens{}
	for {
		page, err := svc.ListDaemons(context.TODO(), input)
		if err != nil {
			var unsupported *ecstypes.UnsupportedFeatureException
			if ecsClusterNotFound(err) {
				return nil
			}
			if input.NextToken == nil && errors.As(err, &unsupported) {
				return g.skipUnavailable(fmt.Sprintf("ECS daemons of cluster %q", cluster.name), err, "aws_ecs_daemon")
			}
			return err
		}
		if err := seen.check("ListDaemons", page.NextToken, false); err != nil {
			return err
		}
		for _, summary := range page.DaemonSummariesList {
			id := StringValue(summary.DaemonArn)
			if len(names) != 0 && !names[arnLastSegment(id, "/")] {
				continue
			}
			if summary.Status != ecstypes.DaemonStatusActive {
				g.countUnready(false, "aws_ecs_daemon", id, awsStateReason(string(summary.Status)))
				continue
			}
			if err := g.addECSDaemon(svc, cluster, id); err != nil {
				return err
			}
		}
		if !awsHasMorePages(page.NextToken) {
			return nil
		}
		input.NextToken = page.NextToken
	}
}

func (g *EcsGenerator) addECSDaemon(svc *ecsSDKReader, cluster ecsClusterReference, id string) error {
	prefix := strings.TrimSuffix(cluster.arn, "cluster/"+cluster.name) + "daemon/" + cluster.name + "/"
	name, ok := strings.CutPrefix(id, prefix)
	if !ok || name == "" || strings.Contains(name, "/") {
		return fmt.Errorf("invalid ECS daemon ARN for cluster %s", cluster.name)
	}
	output, err := svc.DescribeDaemon(context.TODO(), &ecs.DescribeDaemonInput{DaemonArn: &id})
	if err != nil {
		var missing *ecstypes.DaemonNotFoundException
		if errors.As(err, &missing) || ecsClusterNotFound(err) {
			return nil
		}
		return err
	}
	d := output.Daemon
	if d == nil || StringValue(d.DaemonArn) != id || StringValue(d.ClusterArn) != cluster.arn {
		return fmt.Errorf("unexpected DescribeDaemon identity for %s", id)
	}
	// During rollouts the provider reads only the first revision, which can
	// omit capacity providers still running another revision.
	if d.Status != ecstypes.DaemonStatusActive || len(d.CurrentRevisions) != 1 {
		g.countUnready(false, "aws_ecs_daemon", id, awsStateReason(string(d.Status)))
		return nil
	}
	current := d.CurrentRevisions[0]
	revisionID := StringValue(current.Arn)
	if revisionID == "" || len(current.CapacityProviders) == 0 {
		g.countUnready(false, "aws_ecs_daemon", id, importreport.ReasonNotReady)
		return nil
	}
	for _, cp := range current.CapacityProviders {
		if StringValue(cp.Arn) == "" {
			g.countUnready(false, "aws_ecs_daemon", id, importreport.ReasonNotReady)
			return nil
		}
	}
	result, err := svc.DescribeDaemonRevisions(context.TODO(), &ecs.DescribeDaemonRevisionsInput{DaemonRevisionArns: []string{revisionID}})
	if err != nil {
		return err
	}
	if err := ecsCheckFailures(result.Failures); err != nil {
		return err
	}
	if len(result.DaemonRevisions) == 0 && len(result.Failures) != 0 {
		g.countUnready(false, "aws_ecs_daemon", id, importreport.ReasonNotReady)
		return nil
	}
	if len(result.DaemonRevisions) != 1 || StringValue(result.DaemonRevisions[0].DaemonRevisionArn) != revisionID {
		return fmt.Errorf("unexpected DescribeDaemonRevisions result for %s", id)
	}
	revision := result.DaemonRevisions[0]
	if StringValue(revision.DaemonTaskDefinitionArn) == "" {
		g.countUnready(false, "aws_ecs_daemon", id, importreport.ReasonNotReady)
		return nil
	}
	// The provider reads the task definition and capacity providers from the
	// current revision but only preserves these optional flags from prior state.
	attrs := map[string]string{"arn": id}
	if revision.EnableECSManagedTags != nil {
		attrs["enable_ecs_managed_tags"] = strconv.FormatBool(*revision.EnableECSManagedTags)
	}
	if revision.EnableExecuteCommand != nil {
		attrs["enable_execute_command"] = strconv.FormatBool(*revision.EnableExecuteCommand)
	}
	if revision.PropagateTags != "" {
		attrs["propagate_tags"] = string(revision.PropagateTags)
	}
	resource := terraformutils.NewResource(id, awsResourceNameWithLengths(cluster.name, name), "aws_ecs_daemon", "aws", attrs, ecsAllowEmptyValues, nil)
	// AWS provider 6.50+ exposes an ARN identity, not an id attribute.
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	g.Resources = append(g.Resources, resource)
	return nil
}
