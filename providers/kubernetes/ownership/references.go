// SPDX-License-Identifier: Apache-2.0

package ownership

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func asMap(raw any) map[string]any { m, _ := raw.(map[string]any); return m }
func field(m map[string]any, path ...string) map[string]any {
	for _, key := range path {
		m = asMap(m[key])
	}
	return m
}
func list(m map[string]any, key string) []any { items, _ := m[key].([]any); return items }

var ec2ID = lazyregexp.New(`^(vol|subnet|sg|ami)-([0-9a-f]{8}|[0-9a-f]{17})$`)

func (e *Evidence) dependencies(gk, ns string, object, spec map[string]any) {
	switch gk {
	case "argoproj.io/Application":
		// Projects live in the control plane, not necessarily the app namespace.
		e.add("argo-project", spec["project"])
		destination := field(spec, "destination")
		namespace, _ := destination["namespace"].(string)
		e.add("destination-namespace", namespace)
		// Argo uses Helm as a renderer, not a release manager. Destinations may be remote.
		e.namespaced("helm-render", namespace, field(spec, "source", "helm")["releaseName"])
		for _, raw := range list(spec, "sources") {
			e.namespaced("helm-render", namespace, field(asMap(raw), "helm")["releaseName"])
		}
	case "karpenter.k8s.aws/EC2NodeClass":
		for _, selector := range []struct{ key, prefix, relation string }{{"subnetSelectorTerms", "subnet", "subnet"}, {"securityGroupSelectorTerms", "sg", "security-group"}, {"amiSelectorTerms", "ami", "ami"}} {
			for _, term := range list(spec, selector.key) {
				e.awsID(selector.relation, selector.prefix, asMap(term)["id"])
			}
		}
	case "/ServiceAccount":
		e.imagePullSecrets(ns, object)
	case "/Pod":
		e.pod(ns, spec)
	case "apps/Deployment", "apps/DaemonSet", "apps/ReplicaSet", "apps/StatefulSet", "batch/Job", "/ReplicationController":
		e.pod(ns, field(spec, "template", "spec"))
		if gk == "apps/StatefulSet" {
			e.namespaced("service", ns, spec["serviceName"])
			for _, claim := range list(spec, "volumeClaimTemplates") {
				e.add("storage-class", field(asMap(claim), "spec")["storageClassName"])
			}
		}
	case "batch/CronJob":
		e.pod(ns, field(spec, "jobTemplate", "spec", "template", "spec"))
	case "/PersistentVolumeClaim":
		e.add("storage-class", spec["storageClassName"])
		e.add("pv", spec["volumeName"])
	case "/PersistentVolume":
		e.add("storage-class", spec["storageClassName"])
		ref := field(spec, "claimRef")
		namespace, _ := ref["namespace"].(string)
		e.namespaced("pvc", namespace, ref["name"])
		csi := field(spec, "csi")
		if csi["driver"] == "ebs.csi.aws.com" || csi["driver"] == "ebs.csi.eks.amazonaws.com" {
			e.awsID("ebs-volume", "vol", csi["volumeHandle"])
		}
		for _, key := range []string{"controllerPublishSecretRef", "controllerExpandSecretRef", "nodeStageSecretRef", "nodePublishSecretRef", "nodeExpandSecretRef"} {
			secret := field(csi, key)
			secretNS, _ := secret["namespace"].(string)
			e.namespaced("secret", secretNS, secret["name"])
		}
	case "storage.k8s.io/StorageClass":
		e.add("provisioner", object["provisioner"])
	case "networking.k8s.io/Ingress":
		for _, tls := range list(spec, "tls") {
			e.namespaced("secret", ns, asMap(tls)["secretName"])
		}
	case "networking.k8s.io/IngressClass":
		ref := field(spec, "parameters")
		if ref["apiGroup"] == "elbv2.k8s.aws" && ref["kind"] == "IngressClassParams" && (ref["scope"] == nil || ref["scope"] == "Cluster") && ref["namespace"] == nil {
			e.add("ingress-class-params", ref["name"])
		}
	case "elbv2.k8s.aws/IngressClassParams":
		e.add("alb-group", field(spec, "group")["name"])
	case "gateway.networking.k8s.io/Gateway":
		for _, raw := range list(spec, "listeners") {
			e.routeRefs(ns, field(asMap(raw), "tls")["certificateRefs"], "", "Secret")
		}
		e.lbConfig(ns, field(spec, "infrastructure", "parametersRef"))
	case "gateway.networking.k8s.io/GatewayClass":
		ref := field(spec, "parametersRef")
		namespace, _ := ref["namespace"].(string)
		e.lbConfig(namespace, ref)
	case "gateway.k8s.aws/TargetGroupConfiguration":
		ref := field(spec, "targetReference")
		if (ref["group"] == nil || ref["group"] == "") && (ref["kind"] == nil || ref["kind"] == "Service") {
			e.namespaced("service", ns, ref["name"])
		}
	}
}

func (e *Evidence) lbConfig(ns string, ref map[string]any) {
	if ref["group"] == "gateway.k8s.aws" && ref["kind"] == "LoadBalancerConfiguration" {
		e.namespaced("load-balancer-configuration", ns, ref["name"])
	}
}

func (e *Evidence) awsID(relation, prefix string, raw any) {
	id, _ := raw.(string)
	if match := ec2ID.FindStringSubmatch(id); match != nil && match[1] == prefix {
		e.add(relation, id)
	}
}

func (e *Evidence) imagePullSecrets(ns string, spec map[string]any) {
	for _, raw := range list(spec, "imagePullSecrets") {
		e.namespaced("secret", ns, asMap(raw)["name"])
	}
}

func (e *Evidence) pod(ns string, spec map[string]any) {
	e.namespaced("service-account", ns, spec["serviceAccountName"])
	e.imagePullSecrets(ns, spec)
	for _, key := range []string{"initContainers", "containers", "ephemeralContainers"} {
		for _, raw := range list(spec, key) {
			c := asMap(raw)
			for _, env := range list(c, "env") {
				source := field(asMap(env), "valueFrom")
				e.namespaced("secret", ns, field(source, "secretKeyRef")["name"])
				e.namespaced("config-map", ns, field(source, "configMapKeyRef")["name"])
			}
			for _, env := range list(c, "envFrom") {
				e.namespaced("secret", ns, field(asMap(env), "secretRef")["name"])
				e.namespaced("config-map", ns, field(asMap(env), "configMapRef")["name"])
			}
		}
	}
	for _, raw := range list(spec, "volumes") {
		v := asMap(raw)
		e.namespaced("secret", ns, field(v, "secret")["secretName"])
		e.namespaced("config-map", ns, field(v, "configMap")["name"])
		e.namespaced("pvc", ns, field(v, "persistentVolumeClaim")["claimName"])
		e.namespaced("secret", ns, field(v, "csi", "nodePublishSecretRef")["name"])
		for _, entry := range list(field(v, "projected"), "sources") {
			e.namespaced("secret", ns, field(asMap(entry), "secret")["name"])
			e.namespaced("config-map", ns, field(asMap(entry), "configMap")["name"])
		}
	}
}
