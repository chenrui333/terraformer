//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() { kubernetesGraph = readKubernetesGraph }

// Kubernetes exports have no intrinsic cluster identity. The explicit ARN
// selects a complete EKS observation; it does not authenticate the local file.
var clusterARNPattern = regexp.MustCompile(`^arn:aws:eks:([a-z]{2}-[a-z]+-[0-9]+):([0-9]{12}):cluster/([a-zA-Z0-9][a-zA-Z0-9_-]{0,99})$`)
var associationID = regexp.MustCompile(`^a-[a-z0-9]+$`)

func readKubernetesGraph(path, clusterARN string, aws []inventory.Snapshot) (inventory.Snapshot, error) {
	var snapshot inventory.Snapshot
	scope := clusterARNPattern.FindStringSubmatch(clusterARN)
	if scope == nil || strings.HasPrefix(scope[1], "cn-") {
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
			if targetType := localReferenceTypes[relation]; targetType != "" {
				r.Links = append(r.Links, inventory.Link{Type: targetType, ID: strings.Replace(target, ":", "/", 1), Relation: relation})
			} else if link, ok := index.links[ref]; ok {
				link.Relation = relation
				// EC2 IDs and Karpenter role names carry no explicit account scope.
				link.Inferred = relation != "irsa" && relation != "target-group"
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
var localReferenceTypes = map[string]string{
	"argo-project": "AppProject.argoproj.io", "ec2-node-class": "EC2NodeClass.karpenter.k8s.aws",
	"ingress-class": "IngressClass.networking.k8s.io", "ingress-class-params": "IngressClassParams.elbv2.k8s.aws",
	"gateway-class": "GatewayClass.gateway.networking.k8s.io", "gateway": "Gateway.gateway.networking.k8s.io",
	"load-balancer-configuration": "LoadBalancerConfiguration.gateway.k8s.aws",
	"storage-class":               "StorageClass.storage.k8s.io", "pv": "PersistentVolume", "pvc": "PersistentVolumeClaim",
	"service": "Service", "service-account": "ServiceAccount", "secret": "Secret", "target-secret": "Secret", "config-map": "ConfigMap",
	"cluster-secret-store": "ClusterSecretStore.external-secrets.io", "secret-store": "SecretStore.external-secrets.io",
}

type clusterAWSIndex struct {
	// Keyed by the exact reference (including IAM path), never a display name.
	links        map[string]inventory.Link
	associations map[string]inventory.Link
}

func clusterIndex(aws []inventory.Snapshot, region, account, cluster string) (clusterAWSIndex, error) {
	idx := clusterAWSIndex{links: map[string]inventory.Link{}, associations: map[string]inventory.Link{}}
	seen := map[string]bool{}
	found := false
	for _, s := range aws {
		if s.Provider != "aws" || s.Version != inventory.Version || s.Account != account {
			continue
		}
		for _, c := range s.Collections {
			wantRegion := region
			if c.Type == "aws_iam_role" {
				wantRegion = "global"
			}
			if s.Region != wantRegion {
				continue
			}
			if seen[c.Type] {
				return idx, errors.New("ambiguous AWS inventory scope for Kubernetes graph")
			}
			seen[c.Type] = true
			if c.Status != inventory.Complete {
				continue
			}
			for _, r := range c.Resources {
				if r.Ownership != "account" || !slices.Contains(r.Evidence, "caller-account") {
					continue
				}
				link := inventory.Link{Type: c.Type, ID: r.ID, Account: account, Region: s.Region}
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
					path := r.Config["path"]
					if !strings.HasPrefix(path, "/") || !strings.HasSuffix(path, "/") || strings.Contains(r.ID, "/") {
						continue
					}
					idx.links["irsa:arn:aws:iam::"+account+":role"+path+r.ID] = link
					idx.links["iam-role:"+r.ID] = link
				case "aws_lb_target_group":
					if strings.HasPrefix(r.ID, "arn:aws:elasticloadbalancing:"+region+":"+account+":targetgroup/") {
						idx.links["target-group:"+r.ID] = link
					}
				case "aws_ebs_volume":
					idx.links["ebs-volume:"+r.ID] = link
				case "aws_subnet":
					idx.links["subnet:"+r.ID] = link
				case "aws_security_group":
					idx.links["security-group:"+r.ID] = link
				}
			}
		}
	}
	if !found {
		return idx, errors.New("cluster ARN requires a matching caller-account cluster in a complete regional aws_eks_cluster inventory")
	}
	return idx, nil
}
