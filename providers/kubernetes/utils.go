// SPDX-License-Identifier: Apache-2.0

//nolint:staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package kubernetes

import (
	"reflect"
	"strings"

	"github.com/chenrui333/terraformer/providers/kubernetes/ownership"
	"github.com/iancoleman/strcase"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"
)

const manifestTerraformResourceName = "kubernetes_manifest"

type kubernetesResourceID struct {
	group   string
	version string
	kind    string
}

var preferredTerraformResourceNames = map[kubernetesResourceID][]string{
	{group: "apiregistration.k8s.io", version: "v1", kind: "APIService"}:                                {"kubernetes_api_service_v1", "kubernetes_api_service"},
	{group: "apiregistration.k8s.io", version: "v1beta1", kind: "APIService"}:                           {"kubernetes_api_service"},
	{group: "apps", version: "v1", kind: "DaemonSet"}:                                                   {"kubernetes_daemon_set_v1", "kubernetes_daemonset"},
	{group: "apps", version: "v1", kind: "Deployment"}:                                                  {"kubernetes_deployment_v1", "kubernetes_deployment"},
	{group: "apps", version: "v1", kind: "StatefulSet"}:                                                 {"kubernetes_stateful_set_v1", "kubernetes_stateful_set"},
	{group: "apps", version: "v1beta1", kind: "DaemonSet"}:                                              {"kubernetes_daemonset"},
	{group: "apps", version: "v1beta2", kind: "DaemonSet"}:                                              {"kubernetes_daemonset"},
	{group: "autoscaling", version: "v1", kind: "HorizontalPodAutoscaler"}:                              {"kubernetes_horizontal_pod_autoscaler_v1", "kubernetes_horizontal_pod_autoscaler"},
	{group: "autoscaling", version: "v2", kind: "HorizontalPodAutoscaler"}:                              {"kubernetes_horizontal_pod_autoscaler_v2", "kubernetes_horizontal_pod_autoscaler"},
	{group: "autoscaling", version: "v2beta2", kind: "HorizontalPodAutoscaler"}:                         {"kubernetes_horizontal_pod_autoscaler_v2beta2", "kubernetes_horizontal_pod_autoscaler"},
	{group: "batch", version: "v1", kind: "CronJob"}:                                                    {"kubernetes_cron_job_v1", "kubernetes_cron_job"},
	{group: "batch", version: "v1", kind: "Job"}:                                                        {"kubernetes_job_v1", "kubernetes_job"},
	{group: "batch", version: "v1beta1", kind: "CronJob"}:                                               {"kubernetes_cron_job"},
	{group: "certificates.k8s.io", version: "v1", kind: "CertificateSigningRequest"}:                    {"kubernetes_certificate_signing_request_v1", "kubernetes_certificate_signing_request"},
	{group: "certificates.k8s.io", version: "v1beta1", kind: "CertificateSigningRequest"}:               {"kubernetes_certificate_signing_request"},
	{version: "v1", kind: "DefaultServiceAccount"}:                                                      {"kubernetes_default_service_account_v1", "kubernetes_default_service_account"},
	{group: "discovery.k8s.io", version: "v1", kind: "EndpointSlice"}:                                   {"kubernetes_endpoint_slice_v1"},
	{group: "extensions", version: "v1beta1", kind: "DaemonSet"}:                                        {"kubernetes_daemonset"},
	{group: "extensions", version: "v1beta1", kind: "Ingress"}:                                          {"kubernetes_ingress"},
	{group: "rbac.authorization.k8s.io", version: "v1", kind: "ClusterRole"}:                            {"kubernetes_cluster_role_v1", "kubernetes_cluster_role"},
	{group: "rbac.authorization.k8s.io", version: "v1", kind: "ClusterRoleBinding"}:                     {"kubernetes_cluster_role_binding_v1", "kubernetes_cluster_role_binding"},
	{group: "rbac.authorization.k8s.io", version: "v1", kind: "Role"}:                                   {"kubernetes_role_v1", "kubernetes_role"},
	{group: "rbac.authorization.k8s.io", version: "v1", kind: "RoleBinding"}:                            {"kubernetes_role_binding_v1", "kubernetes_role_binding"},
	{group: "networking.k8s.io", version: "v1", kind: "Ingress"}:                                        {"kubernetes_ingress_v1", "kubernetes_ingress"},
	{group: "networking.k8s.io", version: "v1", kind: "IngressClass"}:                                   {"kubernetes_ingress_class_v1", "kubernetes_ingress_class"},
	{group: "networking.k8s.io", version: "v1", kind: "NetworkPolicy"}:                                  {"kubernetes_network_policy_v1", "kubernetes_network_policy"},
	{group: "networking.k8s.io", version: "v1beta1", kind: "Ingress"}:                                   {"kubernetes_ingress"},
	{group: "networking.k8s.io", version: "v1beta1", kind: "IngressClass"}:                              {"kubernetes_ingress_class"},
	{group: "networking.k8s.io", version: "v1beta1", kind: "NetworkPolicy"}:                             {"kubernetes_network_policy"},
	{group: "node.k8s.io", version: "v1", kind: "RuntimeClass"}:                                         {"kubernetes_runtime_class_v1"},
	{group: "policy", version: "v1", kind: "PodDisruptionBudget"}:                                       {"kubernetes_pod_disruption_budget_v1", "kubernetes_pod_disruption_budget"},
	{group: "policy", version: "v1beta1", kind: "PodDisruptionBudget"}:                                  {"kubernetes_pod_disruption_budget"},
	{group: "policy", version: "v1beta1", kind: "PodSecurityPolicy"}:                                    {"kubernetes_pod_security_policy"},
	{group: "scheduling.k8s.io", version: "v1", kind: "PriorityClass"}:                                  {"kubernetes_priority_class_v1", "kubernetes_priority_class"},
	{group: "scheduling.k8s.io", version: "v1beta1", kind: "PriorityClass"}:                             {"kubernetes_priority_class"},
	{group: "storage.k8s.io", version: "v1", kind: "CSIDriver"}:                                         {"kubernetes_csi_driver_v1", "kubernetes_csi_driver"},
	{group: "storage.k8s.io", version: "v1beta1", kind: "CSIDriver"}:                                    {"kubernetes_csi_driver"},
	{group: "storage.k8s.io", version: "v1", kind: "StorageClass"}:                                      {"kubernetes_storage_class_v1", "kubernetes_storage_class"},
	{version: "v1", kind: "ConfigMap"}:                                                                  {"kubernetes_config_map_v1", "kubernetes_config_map"},
	{version: "v1", kind: "Endpoints"}:                                                                  {"kubernetes_endpoints_v1", "kubernetes_endpoints"},
	{version: "v1", kind: "LimitRange"}:                                                                 {"kubernetes_limit_range_v1", "kubernetes_limit_range"},
	{version: "v1", kind: "Namespace"}:                                                                  {"kubernetes_namespace_v1", "kubernetes_namespace"},
	{version: "v1", kind: "PersistentVolume"}:                                                           {"kubernetes_persistent_volume_v1", "kubernetes_persistent_volume"},
	{version: "v1", kind: "PersistentVolumeClaim"}:                                                      {"kubernetes_persistent_volume_claim_v1", "kubernetes_persistent_volume_claim"},
	{version: "v1", kind: "Pod"}:                                                                        {"kubernetes_pod_v1", "kubernetes_pod"},
	{version: "v1", kind: "ReplicationController"}:                                                      {"kubernetes_replication_controller_v1", "kubernetes_replication_controller"},
	{version: "v1", kind: "ResourceQuota"}:                                                              {"kubernetes_resource_quota_v1", "kubernetes_resource_quota"},
	{version: "v1", kind: "Secret"}:                                                                     {"kubernetes_secret_v1", "kubernetes_secret"},
	{version: "v1", kind: "Service"}:                                                                    {"kubernetes_service_v1", "kubernetes_service"},
	{version: "v1", kind: "ServiceAccount"}:                                                             {"kubernetes_service_account_v1", "kubernetes_service_account"},
	{group: "admissionregistration.k8s.io", version: "v1", kind: "MutatingWebhookConfiguration"}:        {"kubernetes_mutating_webhook_configuration_v1", "kubernetes_mutating_webhook_configuration"},
	{group: "admissionregistration.k8s.io", version: "v1", kind: "ValidatingAdmissionPolicy"}:           {"kubernetes_validating_admission_policy_v1"},
	{group: "admissionregistration.k8s.io", version: "v1", kind: "ValidatingWebhookConfiguration"}:      {"kubernetes_validating_webhook_configuration_v1", "kubernetes_validating_webhook_configuration"},
	{group: "admissionregistration.k8s.io", version: "v1beta1", kind: "MutatingWebhookConfiguration"}:   {"kubernetes_mutating_webhook_configuration"},
	{group: "admissionregistration.k8s.io", version: "v1beta1", kind: "ValidatingWebhookConfiguration"}: {"kubernetes_validating_webhook_configuration"},
}

// Dynamic imports are limited to provider resources that are importable but not
// exposed through kubernetes.Interface in the pinned client-go version.
var dynamicClientResources = map[kubernetesResourceID]struct{}{
	{group: "apiregistration.k8s.io", version: "v1", kind: "APIService"}:        {},
	{group: "apiregistration.k8s.io", version: "v1beta1", kind: "APIService"}:   {},
	{group: "autoscaling", version: "v2beta2", kind: "HorizontalPodAutoscaler"}: {},
	{group: "policy", version: "v1beta1", kind: "PodSecurityPolicy"}:            {},
}

// Native manifest imports are limited to declarative Kubernetes APIs that the
// Terraform provider does not expose as first-class resources in every version.
var nativeManifestResources = map[kubernetesResourceID]struct{}{
	{group: "admissionregistration.k8s.io", version: "v1", kind: "MutatingAdmissionPolicy"}:                {},
	{group: "admissionregistration.k8s.io", version: "v1", kind: "MutatingAdmissionPolicyBinding"}:         {},
	{group: "admissionregistration.k8s.io", version: "v1", kind: "ValidatingAdmissionPolicy"}:              {},
	{group: "admissionregistration.k8s.io", version: "v1", kind: "ValidatingAdmissionPolicyBinding"}:       {},
	{group: "admissionregistration.k8s.io", version: "v1beta1", kind: "MutatingAdmissionPolicy"}:           {},
	{group: "admissionregistration.k8s.io", version: "v1beta1", kind: "MutatingAdmissionPolicyBinding"}:    {},
	{group: "admissionregistration.k8s.io", version: "v1beta1", kind: "ValidatingAdmissionPolicy"}:         {},
	{group: "admissionregistration.k8s.io", version: "v1beta1", kind: "ValidatingAdmissionPolicyBinding"}:  {},
	{group: "admissionregistration.k8s.io", version: "v1alpha1", kind: "MutatingAdmissionPolicy"}:          {},
	{group: "admissionregistration.k8s.io", version: "v1alpha1", kind: "MutatingAdmissionPolicyBinding"}:   {},
	{group: "admissionregistration.k8s.io", version: "v1alpha1", kind: "ValidatingAdmissionPolicy"}:        {},
	{group: "admissionregistration.k8s.io", version: "v1alpha1", kind: "ValidatingAdmissionPolicyBinding"}: {},
	{group: "apps", version: "v1", kind: "ReplicaSet"}:                                                     {},
	{group: "certificates.k8s.io", version: "v1", kind: "ClusterTrustBundle"}:                              {},
	{group: "certificates.k8s.io", version: "v1beta1", kind: "ClusterTrustBundle"}:                         {},
	{group: "certificates.k8s.io", version: "v1alpha1", kind: "ClusterTrustBundle"}:                        {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1", kind: "FlowSchema"}:                             {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1", kind: "PriorityLevelConfiguration"}:             {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1beta3", kind: "FlowSchema"}:                        {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1beta3", kind: "PriorityLevelConfiguration"}:        {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1beta2", kind: "FlowSchema"}:                        {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1beta2", kind: "PriorityLevelConfiguration"}:        {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1beta1", kind: "FlowSchema"}:                        {},
	{group: "flowcontrol.apiserver.k8s.io", version: "v1beta1", kind: "PriorityLevelConfiguration"}:        {},
	{group: "networking.k8s.io", version: "v1", kind: "ServiceCIDR"}:                                       {},
	{group: "networking.k8s.io", version: "v1beta1", kind: "ServiceCIDR"}:                                  {},
	{group: "resource.k8s.io", version: "v1", kind: "DeviceClass"}:                                         {},
	{group: "resource.k8s.io", version: "v1", kind: "DeviceTaintRule"}:                                     {},
	{group: "resource.k8s.io", version: "v1", kind: "ResourceClaim"}:                                       {},
	{group: "resource.k8s.io", version: "v1", kind: "ResourceClaimTemplate"}:                               {},
	{group: "resource.k8s.io", version: "v1beta2", kind: "DeviceClass"}:                                    {},
	{group: "resource.k8s.io", version: "v1beta2", kind: "DeviceTaintRule"}:                                {},
	{group: "resource.k8s.io", version: "v1beta2", kind: "ResourceClaim"}:                                  {},
	{group: "resource.k8s.io", version: "v1beta2", kind: "ResourceClaimTemplate"}:                          {},
	{group: "resource.k8s.io", version: "v1beta1", kind: "DeviceClass"}:                                    {},
	{group: "resource.k8s.io", version: "v1beta1", kind: "ResourceClaim"}:                                  {},
	{group: "resource.k8s.io", version: "v1beta1", kind: "ResourceClaimTemplate"}:                          {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "DeviceClass"}:                                   {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "DeviceTaintRule"}:                               {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "ResourceClaim"}:                                 {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "ResourceClaimTemplate"}:                         {},
	{group: "scheduling.k8s.io", version: "v1beta1", kind: "Workload"}:                                     {},
	{group: "scheduling.k8s.io", version: "v1alpha3", kind: "Workload"}:                                    {},
	{group: "scheduling.k8s.io", version: "v1alpha2", kind: "Workload"}:                                    {},
	{group: "scheduling.k8s.io", version: "v1alpha1", kind: "Workload"}:                                    {},
	{group: "storage.k8s.io", version: "v1", kind: "VolumeAttributesClass"}:                                {},
	{group: "storage.k8s.io", version: "v1beta1", kind: "VolumeAttributesClass"}:                           {},
	{group: "storage.k8s.io", version: "v1alpha1", kind: "VolumeAttributesClass"}:                          {},
	{group: "storagemigration.k8s.io", version: "v1", kind: "StorageVersionMigration"}:                     {},
	{group: "storagemigration.k8s.io", version: "v1beta1", kind: "StorageVersionMigration"}:                {},
	{group: "storagemigration.k8s.io", version: "v1alpha1", kind: "StorageVersionMigration"}:               {},
	{version: "v1", kind: "PodTemplate"}:                                                                   {},
}

// These native APIs may be listable and manageable, but importing them as
// Terraform-owned resources would capture runtime/controller generated state.
var skippedImportResources = map[kubernetesResourceID]struct{}{
	{group: "internal.apiserver.k8s.io", version: "v1alpha1", kind: "StorageVersion"}:  {},
	{group: "apps", version: "v1", kind: "ControllerRevision"}:                         {},
	{group: "apps", version: "v1beta2", kind: "ControllerRevision"}:                    {},
	{group: "apps", version: "v1beta1", kind: "ControllerRevision"}:                    {},
	{group: "certificates.k8s.io", version: "v1", kind: "PodCertificateRequest"}:       {},
	{group: "certificates.k8s.io", version: "v1beta1", kind: "PodCertificateRequest"}:  {},
	{group: "certificates.k8s.io", version: "v1alpha1", kind: "PodCertificateRequest"}: {},
	{group: "coordination.k8s.io", version: "v1beta1", kind: "LeaseCandidate"}:         {},
	{group: "coordination.k8s.io", version: "v1alpha2", kind: "LeaseCandidate"}:        {},
	{group: "coordination.k8s.io", version: "v1alpha1", kind: "LeaseCandidate"}:        {},
	{group: "lifecycle.k8s.io", version: "v1alpha1", kind: "Eviction"}:                 {},
	{group: "lifecycle.k8s.io", version: "v1alpha1", kind: "EvictionRequest"}:          {},
	{group: "networking.k8s.io", version: "v1", kind: "IPAddress"}:                     {},
	{group: "networking.k8s.io", version: "v1beta1", kind: "IPAddress"}:                {},
	{group: "resource.k8s.io", version: "v1", kind: "ResourceSlice"}:                   {},
	{group: "resource.k8s.io", version: "v1beta2", kind: "ResourceSlice"}:              {},
	{group: "resource.k8s.io", version: "v1beta1", kind: "ResourceSlice"}:              {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "PodSchedulingContext"}:      {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "ResourcePoolStatusRequest"}: {},
	{group: "resource.k8s.io", version: "v1alpha3", kind: "ResourceSlice"}:             {},
	{group: "resource.k8s.io", version: "v1alpha2", kind: "PodSchedulingContext"}:      {},
	{group: "resource.k8s.io", version: "v1alpha2", kind: "ResourceSlice"}:             {},
	{group: "resource.k8s.io", version: "v1alpha1", kind: "PodScheduling"}:             {},
	{group: "scheduling.k8s.io", version: "v1beta1", kind: "PodGroup"}:                 {},
	{group: "scheduling.k8s.io", version: "v1alpha3", kind: "CompositePodGroup"}:       {},
	{group: "scheduling.k8s.io", version: "v1alpha3", kind: "PodGroup"}:                {},
	{group: "scheduling.k8s.io", version: "v1alpha2", kind: "PodGroup"}:                {},
	{group: "scheduling.k8s.io", version: "v1alpha1", kind: "PodGroup"}:                {},
	{group: "storage.k8s.io", version: "v1", kind: "CSINode"}:                          {},
	{group: "storage.k8s.io", version: "v1beta1", kind: "CSINode"}:                     {},
	{group: "storage.k8s.io", version: "v1", kind: "CSIStorageCapacity"}:               {},
	{group: "storage.k8s.io", version: "v1beta1", kind: "CSIStorageCapacity"}:          {},
	{group: "storage.k8s.io", version: "v1alpha1", kind: "CSIStorageCapacity"}:         {},
	{group: "storage.k8s.io", version: "v1", kind: "VolumeAttachment"}:                 {},
	{group: "storage.k8s.io", version: "v1beta1", kind: "VolumeAttachment"}:            {},
	{group: "storage.k8s.io", version: "v1alpha1", kind: "VolumeAttachment"}:           {},
}

// client-go group accessor names collapse DNS groups to their first label
// (for example, rbac.authorization.k8s.io -> RbacV1), so require exact API
// groups before reflection to avoid treating CRDs like apps.example.com as
// native apps resources.
var typedClientSetAPIGroups = map[string]struct{}{
	"":                             {},
	"admissionregistration.k8s.io": {},
	"apps":                         {},
	"authentication.k8s.io":        {},
	"authorization.k8s.io":         {},
	"autoscaling":                  {},
	"batch":                        {},
	"certificates.k8s.io":          {},
	"coordination.k8s.io":          {},
	"discovery.k8s.io":             {},
	"events.k8s.io":                {},
	"extensions":                   {},
	"flowcontrol.apiserver.k8s.io": {},
	"internal.apiserver.k8s.io":    {},
	"lifecycle.k8s.io":             {},
	"networking.k8s.io":            {},
	"node.k8s.io":                  {},
	"policy":                       {},
	"rbac.authorization.k8s.io":    {},
	"resource.k8s.io":              {},
	"scheduling.k8s.io":            {},
	"storagemigration.k8s.io":      {},
	"storage.k8s.io":               {},
}

func isNativeAPIGroup(group string) bool {
	_, ok := typedClientSetAPIGroups[group]
	return ok
}

func extractClientSetFuncGroupName(group, version string) string {
	if !isNativeAPIGroup(group) {
		return ""
	}

	v := strings.Title(version)
	if len(group) > 0 {
		return strings.Title(strings.Split(group, ".")[0]) + v
	}
	return "Core" + v
}

func extractClientSetFuncTypeName(kind string) string {
	if kind == "Endpoints" {
		return kind
	}

	switch string(kind[len(kind)-1]) {
	case "s":
		return kind + "es"
	case "y":
		return strings.TrimSuffix(kind, "y") + "ies"
	}
	return kind + "s"
}

func extractTfResourceName(kind string) string {
	return "kubernetes_" + strcase.ToSnake(kind)
}

func terraformResourceNameCandidates(group, version, kind string) []string {
	candidates := append([]string{}, preferredTerraformResourceNames[kubernetesResourceID{group: group, version: version, kind: kind}]...)
	defaultName := extractTfResourceName(kind)
	for _, name := range candidates {
		if name == defaultName {
			return candidates
		}
	}
	return append(candidates, defaultName)
}

func selectTerraformResourceName(group, version, kind string, hasResourceType func(string) bool) (string, bool) {
	for _, name := range terraformResourceNameCandidates(group, version, kind) {
		if hasResourceType(name) {
			return name, true
		}
	}
	return "", false
}

func selectImportResourceName(
	clientset kubernetes.Interface,
	group string,
	version string,
	resource metav1.APIResource,
	hasResourceType func(string) bool,
) (string, bool, bool) {
	if ownership.SensitiveGroup(group) || skipsImportResource(group, version, resource.Kind) {
		return "", false, false
	}

	terraformResourceName, ok := selectTerraformResourceName(group, version, resource.Kind, hasResourceType)
	if ok {
		if supportsTypedClientResource(clientset, group, version, resource.Kind) {
			return terraformResourceName, false, true
		}
		if supportsDynamicClientResource(group, version, resource.Kind) {
			return terraformResourceName, true, true
		}
		if supportsManifestResource(resource, hasResourceType) &&
			(supportsNativeManifestResource(group, version, resource.Kind) || !isNativeAPIGroup(group)) {
			return manifestTerraformResourceName, true, true
		}
		return "", false, false
	}

	// Keep native typed-client resources on explicit provider resources only.
	// The manifest fallback is for CRDs, other untyped API extensions, and
	// explicitly allowed native APIs without first-class provider resources.
	if supportsNativeManifestResource(group, version, resource.Kind) && supportsManifestResource(resource, hasResourceType) {
		return manifestTerraformResourceName, true, true
	}
	if supportsTypedClientResource(clientset, group, version, resource.Kind) {
		return "", false, false
	}
	if isNativeAPIGroup(group) {
		return "", false, false
	}
	if !supportsManifestResource(resource, hasResourceType) {
		return "", false, false
	}
	return manifestTerraformResourceName, true, true
}

func importSkipPolicyReason(
	clientset kubernetes.Interface,
	group string,
	version string,
	resource metav1.APIResource,
	hasResourceType func(string) bool,
) string {
	if ownership.SensitiveGroup(group) {
		return "External Secrets resources are metadata-only; specs may contain sensitive data"
	}
	if skipsImportResource(group, version, resource.Kind) {
		return "runtime/controller-generated native API is not importable as Terraform-managed configuration"
	}
	if !isNativeAPIGroup(group) {
		return ""
	}
	if supportsNativeManifestResource(group, version, resource.Kind) ||
		supportsTypedClientResource(clientset, group, version, resource.Kind) ||
		supportsDynamicClientResource(group, version, resource.Kind) {
		return ""
	}
	if !supportsManifestResource(resource, hasResourceType) {
		return ""
	}
	return "native API is outside the explicit manifest import policy"
}

func kubernetesResourceLogName(group, version, resourceName string) string {
	if group == "" {
		return version + "/" + resourceName
	}
	return group + "/" + version + "/" + resourceName
}

func supportsDynamicClientResource(group, version, kind string) bool {
	_, ok := dynamicClientResources[kubernetesResourceID{group: group, version: version, kind: kind}]
	return ok
}

func supportsNativeManifestResource(group, version, kind string) bool {
	_, ok := nativeManifestResources[kubernetesResourceID{group: group, version: version, kind: kind}]
	return ok
}

func skipsImportResource(group, version, kind string) bool {
	_, ok := skippedImportResources[kubernetesResourceID{group: group, version: version, kind: kind}]
	return ok
}

func supportsManifestResource(resource metav1.APIResource, hasResourceType func(string) bool) bool {
	if !hasResourceType(manifestTerraformResourceName) {
		return false
	}
	if resource.Kind == "" || strings.Contains(resource.Name, "/") {
		return false
	}

	verbs := sets.NewString(resource.Verbs...)
	return verbs.HasAll("create", "delete", "get", "list", "patch")
}

func supportsTypedClientResource(clientset kubernetes.Interface, group, version, kind string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	groupMethod := reflect.ValueOf(clientset).MethodByName(extractClientSetFuncGroupName(group, version))
	if !groupMethod.IsValid() {
		return false
	}

	groupValues := groupMethod.Call([]reflect.Value{})
	if len(groupValues) == 0 || !groupValues[0].IsValid() {
		return false
	}

	resourceMethod := groupValues[0].MethodByName(extractClientSetFuncTypeName(kind))
	return resourceMethod.IsValid()
}
