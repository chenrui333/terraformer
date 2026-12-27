// SPDX-License-Identifier: Apache-2.0

package kubernetes

import "k8s.io/apimachinery/pkg/runtime/schema"

// nativeKinds lists every kind that client-go's generated clients can list.
// client-go has the same information in its scheme, but importing that links
// all types of all versions, about 15 MiB in every binary with Kubernetes.
// TestNativeKindsMatchScheme prints the entries to change after an upgrade.
var nativeKinds = map[schema.GroupVersion][]string{
	{Version: "v1"}: {"ComponentStatus", "ConfigMap", "Endpoints", "Event", "LimitRange", "Namespace", "Node", "PersistentVolume", "PersistentVolumeClaim", "Pod", "PodTemplate", "ReplicationController", "ResourceQuota", "Secret", "Service", "ServiceAccount"},
	{Group: "admissionregistration.k8s.io", Version: "v1"}:       {"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding", "MutatingWebhookConfiguration", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ValidatingWebhookConfiguration"},
	{Group: "admissionregistration.k8s.io", Version: "v1alpha1"}: {"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"},
	{Group: "admissionregistration.k8s.io", Version: "v1beta1"}:  {"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding", "MutatingWebhookConfiguration", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ValidatingWebhookConfiguration"},
	{Group: "apps", Version: "v1"}:                               {"ControllerRevision", "DaemonSet", "Deployment", "ReplicaSet", "StatefulSet"},
	{Group: "apps", Version: "v1beta1"}:                          {"ControllerRevision", "Deployment", "StatefulSet"},
	{Group: "apps", Version: "v1beta2"}:                          {"ControllerRevision", "DaemonSet", "Deployment", "ReplicaSet", "StatefulSet"},
	{Group: "autoscaling", Version: "v1"}:                        {"HorizontalPodAutoscaler"},
	{Group: "autoscaling", Version: "v2"}:                        {"HorizontalPodAutoscaler"},
	{Group: "batch", Version: "v1"}:                              {"CronJob", "Job"},
	{Group: "batch", Version: "v1beta1"}:                         {"CronJob"},
	{Group: "certificates.k8s.io", Version: "v1"}:                {"CertificateSigningRequest", "ClusterTrustBundle", "PodCertificateRequest"},
	{Group: "certificates.k8s.io", Version: "v1alpha1"}:          {"ClusterTrustBundle"},
	{Group: "certificates.k8s.io", Version: "v1beta1"}:           {"CertificateSigningRequest", "ClusterTrustBundle", "PodCertificateRequest"},
	{Group: "coordination.k8s.io", Version: "v1"}:                {"Lease"},
	{Group: "coordination.k8s.io", Version: "v1alpha2"}:          {"LeaseCandidate"},
	{Group: "coordination.k8s.io", Version: "v1beta1"}:           {"Lease", "LeaseCandidate"},
	{Group: "discovery.k8s.io", Version: "v1"}:                   {"EndpointSlice"},
	{Group: "discovery.k8s.io", Version: "v1beta1"}:              {"EndpointSlice"},
	{Group: "events.k8s.io", Version: "v1"}:                      {"Event"},
	{Group: "events.k8s.io", Version: "v1beta1"}:                 {"Event"},
	{Group: "extensions", Version: "v1beta1"}:                    {"DaemonSet", "Deployment", "Ingress", "NetworkPolicy", "ReplicaSet"},
	{Group: "flowcontrol.apiserver.k8s.io", Version: "v1"}:       {"FlowSchema", "PriorityLevelConfiguration"},
	{Group: "flowcontrol.apiserver.k8s.io", Version: "v1beta1"}:  {"FlowSchema", "PriorityLevelConfiguration"},
	{Group: "flowcontrol.apiserver.k8s.io", Version: "v1beta2"}:  {"FlowSchema", "PriorityLevelConfiguration"},
	{Group: "flowcontrol.apiserver.k8s.io", Version: "v1beta3"}:  {"FlowSchema", "PriorityLevelConfiguration"},
	{Group: "internal.apiserver.k8s.io", Version: "v1alpha1"}:    {"StorageVersion"},
	{Group: "lifecycle.k8s.io", Version: "v1alpha1"}:             {"Eviction", "EvictionRequest"},
	{Group: "networking.k8s.io", Version: "v1"}:                  {"IPAddress", "Ingress", "IngressClass", "NetworkPolicy", "ServiceCIDR"},
	{Group: "networking.k8s.io", Version: "v1beta1"}:             {"IPAddress", "Ingress", "IngressClass", "ServiceCIDR"},
	{Group: "node.k8s.io", Version: "v1"}:                        {"RuntimeClass"},
	{Group: "node.k8s.io", Version: "v1alpha1"}:                  {"RuntimeClass"},
	{Group: "node.k8s.io", Version: "v1beta1"}:                   {"RuntimeClass"},
	{Group: "policy", Version: "v1"}:                             {"PodDisruptionBudget"},
	{Group: "policy", Version: "v1beta1"}:                        {"PodDisruptionBudget"},
	{Group: "rbac.authorization.k8s.io", Version: "v1"}:          {"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding"},
	{Group: "rbac.authorization.k8s.io", Version: "v1alpha1"}:    {"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding"},
	{Group: "rbac.authorization.k8s.io", Version: "v1beta1"}:     {"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding"},
	{Group: "resource.k8s.io", Version: "v1"}:                    {"DeviceClass", "DeviceTaintRule", "ResourceClaim", "ResourceClaimTemplate", "ResourceSlice"},
	{Group: "resource.k8s.io", Version: "v1alpha3"}:              {"DeviceTaintRule", "ResourcePoolStatusRequest"},
	{Group: "resource.k8s.io", Version: "v1beta1"}:               {"DeviceClass", "ResourceClaim", "ResourceClaimTemplate", "ResourceSlice"},
	{Group: "resource.k8s.io", Version: "v1beta2"}:               {"DeviceClass", "DeviceTaintRule", "ResourceClaim", "ResourceClaimTemplate", "ResourceSlice"},
	{Group: "scheduling.k8s.io", Version: "v1"}:                  {"PriorityClass"},
	{Group: "scheduling.k8s.io", Version: "v1alpha3"}:            {"CompositePodGroup", "PodGroup", "Workload"},
	{Group: "scheduling.k8s.io", Version: "v1beta1"}:             {"CompositePodGroup", "PodGroup", "PriorityClass", "Workload"},
	{Group: "storage.k8s.io", Version: "v1"}:                     {"CSIDriver", "CSINode", "CSIStorageCapacity", "StorageClass", "VolumeAttachment", "VolumeAttributesClass"},
	{Group: "storage.k8s.io", Version: "v1alpha1"}:               {"CSIStorageCapacity", "VolumeAttachment", "VolumeAttributesClass"},
	{Group: "storage.k8s.io", Version: "v1beta1"}:                {"CSIDriver", "CSINode", "CSIStorageCapacity", "StorageClass", "VolumeAttachment", "VolumeAttributesClass"},
	{Group: "storagemigration.k8s.io", Version: "v1"}:            {"StorageVersionMigration"},
	{Group: "storagemigration.k8s.io", Version: "v1beta1"}:       {"StorageVersionMigration"},
}
