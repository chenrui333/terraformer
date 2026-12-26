//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"cmp"
	"errors"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() { kubernetesGraph = readKubernetesGraph }

// Kubernetes exports have no intrinsic cluster identity. The explicit ARN
// selects an EKS observation; it does not authenticate the local file.
var clusterARNPattern = lazyregexp.New(`^arn:aws:eks:([a-z]{2}-[a-z]+-[0-9]+):([0-9]{12}):cluster/([a-zA-Z0-9][a-zA-Z0-9_-]{0,99})$`)
var associationID = lazyregexp.New(`^a-[a-z0-9]+$`)

func readKubernetesGraph(path, clusterARN string, aws []inventory.Snapshot) (inventory.Snapshot, error) {
	var snapshot inventory.Snapshot
	scope := clusterARNPattern.FindStringSubmatch(clusterARN)
	if scope == nil || inventory.AWSPartition(scope[1]) != "aws" {
		return snapshot, errors.New("expected a commercial AWS EKS cluster ARN")
	}
	index, err := clusterIndex(aws, scope[1], scope[2], scope[3])
	if err != nil {
		return snapshot, err
	}
	var report clusterReport
	if err := report.read(path); err != nil {
		return snapshot, err
	}
	snapshot = inventory.Snapshot{Provider: report.Provider, Version: inventory.Version, Account: clusterARN, Region: scope[1]}
	for _, row := range report.Resources {
		kind := row.Kind
		if group, _, ok := strings.Cut(row.APIVersion, "/"); ok {
			kind += "." + group
		}
		// report.read sorted the observations by group and kind. Never
		// interpret an arbitrary local export as a complete collection.
		n := len(snapshot.Collections)
		if n == 0 || snapshot.Collections[n-1].Type != kind {
			snapshot.Collections = append(snapshot.Collections, inventory.Collection{Type: kind, Status: inventory.Incomplete})
		}
		collection := &snapshot.Collections[len(snapshot.Collections)-1]
		id := row.Name
		if row.Namespace != "" {
			id = row.Namespace + "/" + row.Name
		}
		r := inventory.Resource{ID: id, Ownership: "unknown", Evidence: row.Owners}
		if row.Ownership == "external" {
			r.Ownership = "external"
		}
		for _, ref := range row.Relationships {
			relation, target, ok := strings.Cut(ref, ":")
			if !ok {
				continue
			}
			if targetType := localReferenceType(relation); targetType != "" {
				r.Links = append(r.Links, inventory.Link{Type: targetType, ID: strings.Replace(target, ":", "/", 1), Relation: relation})
			} else if link, ok := index.awsLink(relation, target, ref); ok {
				r.Links = append(r.Links, link)
			}
		}
		if kind == "ServiceAccount" {
			if link, ok := index.associations[id]; ok {
				r.Links = append(r.Links, link)
			}
		}
		collection.Resources = append(collection.Resources, r)
	}
	if err := snapshot.Normalize(); err != nil {
		return inventory.Snapshot{}, err
	}
	return snapshot, nil
}

// Only local object references. Argo destination names and Helm render
// inputs do not identify objects in the cluster hosting the Application.
func localReferenceType(relation string) string {
	switch relation {
	case "ec2-node-class":
		return "EC2NodeClass.karpenter.k8s.aws"
	case "ingress-class":
		return "IngressClass.networking.k8s.io"
	case "ingress-class-params":
		return "IngressClassParams.elbv2.k8s.aws"
	case "gateway-class":
		return "GatewayClass.gateway.networking.k8s.io"
	case "gateway":
		return "Gateway.gateway.networking.k8s.io"
	case "load-balancer-configuration":
		return "LoadBalancerConfiguration.gateway.k8s.aws"
	case "storage-class":
		return "StorageClass.storage.k8s.io"
	case "pv":
		return "PersistentVolume"
	case "pvc":
		return "PersistentVolumeClaim"
	case "service":
		return "Service"
	case "service-account":
		return "ServiceAccount"
	case "secret", "target-secret", "merge-secret":
		return "Secret"
	case "config-map":
		return "ConfigMap"
	case "generated-by":
		return "ExternalSecret.external-secrets.io"
	case "cluster-secret-store":
		return "ClusterSecretStore.external-secrets.io"
	case "secret-store":
		return "SecretStore.external-secrets.io"
	default:
		return ""
	}
}

type clusterAWSIndex struct {
	links        map[string]inventory.Link
	associations map[string]inventory.Link
	rolePaths    map[roleKey]string
}

type roleKey struct{ account, name string }

// The ownership projection already validated the ARN syntax. Exact references
// carry their own scope even when no corresponding AWS collection was read.
func (idx clusterAWSIndex) awsLink(relation, target, ref string) (inventory.Link, bool) {
	if relation != "irsa" && relation != "target-group" {
		link, ok := idx.links[ref]
		link.Relation = relation
		link.Inferred = true
		return link, ok
	}
	parts := strings.SplitN(target, ":", 6)
	if len(parts) != 6 || parts[1] != "aws" {
		return inventory.Link{}, false
	}
	if relation == "target-group" {
		return inventory.Link{Relation: relation, Type: "aws_lb_target_group", Region: parts[3], Account: parts[4], ID: target}, true
	}
	// Role names are unique per account, but a mismatched path must
	// remain unresolved rather than attach to a different role.
	resource := parts[5]
	i := strings.LastIndexByte(resource, '/')
	if i < 0 || i == len(resource)-1 {
		return inventory.Link{}, false
	}
	id := resource[i+1:]
	if path, ok := idx.rolePaths[roleKey{parts[4], id}]; ok && "role"+path+id != resource {
		id = target
	}
	return inventory.Link{Relation: relation, Type: "aws_iam_role", Region: "global", Account: parts[4], ID: id}, true
}

func clusterIndex(aws []inventory.Snapshot, region, account, cluster string) (clusterAWSIndex, error) {
	idx := clusterAWSIndex{links: map[string]inventory.Link{}, associations: map[string]inventory.Link{}, rolePaths: map[roleKey]string{}}
	found := false
	for _, s := range aws {
		if s.Provider != "aws" {
			continue
		}
		if s.Version == inventory.Version2 && (s.Provenance == nil || s.Provenance.Partition != inventory.AWSPartition(region)) {
			return clusterAWSIndex{}, errors.New("cluster and AWS inventory partitions differ")
		}
		if s.Version != inventory.Version && s.Version != inventory.Version2 {
			return clusterAWSIndex{}, errors.New("unsupported AWS inventory version")
		}
		for _, c := range s.Collections {
			if c.Type == "aws_iam_role" && s.Region == "global" {
				for _, r := range c.Resources {
					idx.rolePaths[roleKey{cmp.Or(r.OwnerAccount, s.Account), r.ID}] = r.Config["path"]
				}
			}
			if s.Account != account || c.Status != inventory.Complete && c.Status != inventory.Incomplete {
				continue
			}
			switch c.Type {
			case "aws_iam_role", "aws_iam_instance_profile":
				if s.Region != "global" {
					continue
				}
			case "aws_eks_cluster", "aws_eks_pod_identity_association", "aws_subnet", "aws_security_group":
				if s.Region != region {
					continue
				}
			default:
				continue
			}
			for _, r := range c.Resources {
				// Only regional network IDs can refer to a shared resource.
				// Names and Pod Identity subjects are local to the selected account.
				owner := cmp.Or(r.OwnerAccount, s.Account)
				if owner != account && c.Type != "aws_subnet" && c.Type != "aws_security_group" {
					continue
				}
				link := inventory.Link{Type: c.Type, ID: r.ID, Account: owner, Region: s.Region}
				switch c.Type {
				case "aws_eks_cluster":
					found = found || r.ID == cluster
				case "aws_eks_pod_identity_association":
					cfg := r.Config
					prefix, id, ok := strings.Cut(r.ID, ",")
					if !ok || prefix != cluster || !associationID.MatchString(id) || cfg["cluster_name"] != cluster || cfg["namespace"] == "" || cfg["service_account"] == "" {
						continue
					}
					subject := cfg["namespace"] + "/" + cfg["service_account"]
					if _, ok := idx.associations[subject]; ok {
						return idx, errors.New("ambiguous Pod Identity associations for one service account")
					}
					link.Relation = "pod-identity"
					idx.associations[subject] = link
				case "aws_iam_role":
					idx.links["iam-role:"+r.ID] = link
				case "aws_iam_instance_profile":
					idx.links["instance-profile:"+r.ID] = link
				case "aws_subnet":
					idx.links["subnet:"+r.ID] = link
				case "aws_security_group":
					idx.links["security-group:"+r.ID] = link
				}
			}
		}
	}
	if !found {
		return idx, errors.New("cluster ARN requires a matching account, region and name in aws_eks_cluster inventory")
	}
	return idx, nil
}
