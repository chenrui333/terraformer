### Use with Kubernetes

Example:

```
 terraformer import kubernetes --resources=deployments,services,storageclasses
 terraformer import kubernetes --resources=deployments --filter='Name=id;Value=default/web:default/api'
```

`import` and `plan` require `get` on the `kube-system` Namespace. Terraformer
checks its UID before inventory and again before writing. Output ownership
includes the API server and UID, so rebuilding a cluster at the same address
cannot overwrite the previous inventory. Back up older output and regenerate
unverified plans in a fresh destination. `import plan` uses the saved scope
offline; it does not check which cluster Terraform will use later.

Set `KUBE_CONFIG_PATH` (one file) or `KUBE_CONFIG_PATHS` (a path list) and
`KUBE_CTX` to select a cluster for both discovery and refresh. These override
kubectl plugin settings, then `KUBECONFIG` and the usual `~/.kube/config`.
Terraformer does not write cluster credentials or kubeconfig into provider
configuration. Set the same trusted provider environment before running
Terraform or OpenTofu. Protect plans and state: resource contents, including
Kubernetes Secrets, can themselves be sensitive.

Terraformer discovers Kubernetes API resources from the active cluster and imports resources that are available through either the typed Kubernetes client or an explicit dynamic-client import path, and the installed Terraform Kubernetes provider schema.
Each import discovers the cluster's preferred APIs and the installed provider's resource types once. All selected services use the same cluster configuration for that import and follow Kubernetes pagination when listing objects.
If discovery fails, `list` and `--resources='*'` report the error instead of returning an empty list. If only some API groups are unavailable, Terraformer logs them and continues with the groups it could discover.
For `labels`, `annotations` and `env`, Terraformer logs and skips a kind if the first list request is forbidden or the API is no longer found. Other list errors, including any failed or repeated continuation, stop publication. Check the logged skips before applying Terraform. If an ID filter selects an object of a denied kind, the import stops.
This provider's native Kubernetes resource policy is scoped to Kubernetes 1.35 through 1.37; historical alpha APIs that only existed before that support window are not added as native manifest selectors.
Discovered CRDs, other untyped API extensions, and selected native APIs without a first-class Terraform Kubernetes provider type can be imported through `kubernetes_manifest` when the API resource is manageable and the installed provider supports that resource.
Manifest-backed resources use a group/version-qualified resource selector such as `example.com/v1/widgets`, `apps/v1/replicasets`, `v1/podtemplates`, or `admissionregistration.k8s.io/v1/validatingadmissionpolicybindings` to avoid collisions between API resources that share the same plural name.
For selected native manifest-backed resources, beta and alpha variants are supported when the cluster advertises them and they satisfy the required management verbs. For example, use selectors like `certificates.k8s.io/v1beta1/clustertrustbundles`, `scheduling.k8s.io/v1beta1/workloads`, or `storagemigration.k8s.io/v1beta1/storageversionmigrations` on clusters that still serve those versions.
Native Kubernetes API groups only use `kubernetes_manifest` when the resource kind is explicitly selected for manifest-backed import; unselected native kinds are skipped instead of falling through the generic CRD import path. Run with `--verbose` to log native API resources skipped by this policy or by generated-resource safeguards.
Terraformer intentionally skips `PodCertificateRequest` (`podcertificaterequests`) even when served, because kubelets generate these runtime certificate request objects and their specs include pod, node, service account, and proof material that should not become Terraform-owned configuration.
Terraformer also skips native runtime or controller-generated APIs such as `ResourceSlice`, `PodScheduling`/`PodSchedulingContext`, `IPAddress`, `PodGroup`, `CompositePodGroup`, `Eviction`, `EvictionRequest`, `ControllerRevision`, `LeaseCandidate`, `CSINode`, `CSIStorageCapacity`, and `VolumeAttachment`, even when an older served version is not recognized by the pinned typed client.
Structured unsupported-resource metadata for these Kubernetes import-policy skips is tracked in `providers/kubernetes/unsupported_resources.json`.

#### Offline ownership inventory

```sh
kubectl get deployments,services,serviceaccounts,ingresses -A -o json --show-managed-fields > objects.json
terraformer inventory kubernetes --file objects.json
```

Only the first command contacts a cluster. The second reads a local `v1/List`
or typed list such as `apps/v1 DeploymentList` (JSON, at most 64 MiB) and
writes a versioned report to stdout. It needs no kubeconfig, cloud credentials
or provider plugin. Use a build that includes Kubernetes. Protect the input:
even annotations and embedded manifests can contain credentials.

The `resources` array is sorted by API group, kind, namespace and name.
`ownership` is `external` for identified writers, `hint` for heuristic evidence
only, or `unknown` when neither is available. `blocked` indicates that the
ownership guard would withhold the object; `false` does not mean adoption is
safe. `metadata_only` marks sensitive objects including Secrets and External
Secrets. Reports never copy payloads, raw labels, annotations or specs. The
`relationships` array lists selected references, such as IAM roles and route
backends, not ownership claims. Treat identifiers in the report as private.

Use one snapshot per cluster. Duplicate identities, incomplete pages and
ambiguous identity fields fail without a partial report. Include the namespace
for known namespaced kinds; Terraformer does not default it or infer the
scope of unfamiliar CRDs. `scope: snapshot` describes
only the objects supplied, not the completeness or identity of a cluster.
Missing objects do not prove deletion. Omitting `--show-managed-fields` can
hide writers. This report is not input to AWS comparison or adoption.

#### Reading relationships

* Argo CD Applications show their AppProject, destination namespace and
  explicit Helm render names (including multiple sources). A destination may
  be remote, and the project may live in a different namespace; neither
  creates a local graph link. Rendering a chart is not evidence of a Helm release. A
  `conflicts` entry of `argocd+helm` means both writers left ownership
  evidence on that object; labels alone do not qualify.
* Karpenter NodePools and NodeClaims can reference EC2NodeClasses. Classes
  show role or profile names and explicit subnet, security group and AMI
  selector IDs, not tag matches, user data or resolved instances.
* ExternalSecrets show top-level and per-entry store references (`data`
  and `dataFrom`) and target Secret names. For `Owner` (default) and
  `Orphan`, a Secret depends on its producing ExternalSecret in the graph.
  If absent from the list, that Secret stays unresolved and the edge is
  inferred. `Merge` depends on an existing Secret; `None` adds no target.
  Custom manifest targets do not imply a Secret. A Secret with an explicit
  ExternalSecret controller reference retains that dependency even when the
  producer is missing from the list.
  SecretStores and
  ClusterSecretStores show AWS JWT service account references. Only object
  identifiers are projected; no remote keys, templates or credentials.
  Generators and other providers have no provider-specific projection.
* Ingress and Gateway API references include classes, named AWS controller
  parameters, TLS Secrets, route parents, Service backends and request
  mirrors. Only `spec.ingressClassName` links to an IngressClass; the
  legacy annotation identifies a controller class string. TargetGroupBindings
  can reference a Service and a target group.
  Cross-namespace references do not establish a ReferenceGrant, route
  acceptance or actual traffic flow.
* Pod and workload templates show explicit service accounts, image pull
  Secrets, environment and volume references, including projected sources.
  ServiceAccounts also show their own image pull Secret references.
  PVCs and PVs show explicit storage classes and volume or claim references;
  EBS CSI volume IDs are metadata only; AWS inventory does not collect
  EBS volumes. StorageClasses show the
  provisioner. Defaults, selector matches and binding status are not inferred.

#### Correlate an EKS export offline

```sh
terraformer graph --inventory regional.json --inventory iam.json \
  --kubernetes-file objects.json \
  --cluster-arn arn:aws:eks:us-east-1:123456789012:cluster/shop
```

Supply a regional AWS inventory including `aws_eks_cluster` and any other
types to correlate. The global IAM inventory is optional. The ARN must
match an observed EKS cluster by account, region and name. Only
commercial AWS ARNs are supported. **You attest that the file came from
that cluster**; an offline list cannot prove its origin. Use trusted
snapshots. No cluster or AWS API is called by `graph`.

Kubernetes graph nodes use the cluster ARN as account, `Kind.group` (or
core `Kind`) as type and `namespace/name` or cluster-scoped `name` as ID.
All Kubernetes collections are incomplete. A relationship does not imply
management: controller-owned and other external targets keep their AWS
ownership classification. IRSA and target group ARNs specify their own
account and scope, including across accounts. Missing or denied targets
remain unresolved. If an observed IAM role's path differs from the ARN,
the full ARN remains unresolved instead of linking to the same-named role.

Pod Identity requires an observed `aws_eks_pod_identity_association` for
the exact cluster, namespace and service account, not an annotation.
Matches to observed subnet and security group IDs or Karpenter role
and instance profile names are inferred because the references omit
scope. Shared network IDs use the recorded AWS owner account rather
than the observing account. An edge establishes neither effective
permissions nor the absence of another identity mechanism.

#### Controller ownership

An exact ID no longer overrides Helm ownership. Detach the object from its previous manager before adoption. Back up existing state and review removed addresses before replacing generated output: a skipped resource is **not** a request to delete it.

* Terraformer skips objects with owner references, self-referencing Argo CD tracking IDs or Helm's `app.kubernetes.io/managed-by: Helm` label plus both `meta.helm.sh/release-*` annotations. Import the release with the `helm` provider rather than importing chart children separately.
* Recognized GitOps and controller writers of desired fields such as `spec` or `data` in `managedFields` also block import. Status updates, bookkeeping, copied tracking annotations and labels alone do not prove ownership. This applies to full resources and patch imports. Karpenter NodeClaims are generated, not adoption targets.
* Field ownership can outlive a release or application. Removing tracking annotations alone may not unblock import. After stopping reconciliation, arrange a controlled transfer of the desired fields and verify the old writer no longer owns them in `metadata.managedFields`. Terraformer never clears field ownership.
* TargetGroupBindings with AWS stack labels are withheld for review even without managed fields. A generic `controller` manager counts as AWS ownership only when it writes desired fields on a binding with matching stack labels.
* External Secrets APIs (including generators) are metadata-only inventory, not manifest or patch targets. Objects marked for External Secrets reconciliation (including `reconcile.external-secrets.io/created-by`) and Helm storage Secrets or ConfigMaps (`sh.helm.release.v1.*`) are withheld even when selected explicitly. This precaution does not establish who owns a labelled object. Unmarked Secrets can still contain sensitive data.
* An IRSA role annotation, an Ingress backend, a Gateway route parent, an AWS target group or a NodePool's EC2NodeClass reference is a relationship, not proof of ownership. Do not independently adopt cloud resources provisioned by those controllers. Review the corresponding controller and cloud inventory together.
* For independently managed NodePools, EC2NodeClasses, TargetGroupBindings and Gateway API manifests, Terraformer removes last-applied snapshots and known controller hashes or finalizers from desired configuration, not from the observed object. Review remaining defaults, annotations and potentially sensitive fields such as user data before use. Generic manifest discovery does not imply a qualified no-change plan for each CRD.
* A generated `kubernetes_manifest` omits fields that are explicitly `null` in the cluster. The provider reports them like unset fields and removes every `null` before it applies a manifest, so Terraform cannot manage them. Applying the manifest elsewhere gives such a field its CRD default; set it with another tool if the `null` matters.
Objects that the control plane creates are also skipped unless selected by exact ID: RBAC objects labelled `kubernetes.io/bootstrapping: rbac-defaults`, the `default` and `kube-*` system namespaces, `kube-root-ca.crt` ConfigMaps, `system-*` priority classes and the `default/kubernetes` Service. Each service logs how many objects it skipped. `labels` and `annotations` still cover control plane objects. If an existing state already owns a skipped object, select its ID when regenerating so that it is not planned for deletion.
When `labels` or `annotations` are selected with full resource imports, Terraformer keeps the full resource import and skips overlapping metadata-only resources to avoid duplicate Terraform ownership of the same object metadata.
When `env` is selected with full workload imports, Terraformer keeps the full workload import and skips overlapping environment-only resources to avoid duplicate Terraform ownership of the same container environment.
When `configmaps` and `configmapdata` are selected together, Terraformer keeps the full `configmaps` import and skips overlapping data-only resources to avoid duplicate Terraform ownership of the same ConfigMap data.
When `secrets` and `secretdata` are selected together, Terraformer keeps the full `secrets` import and skips overlapping data-only resources to avoid duplicate Terraform ownership of the same Secret data.
Because `kubernetes_secret_v1_data` only accepts string data, `secretdata` skips Secrets containing non-UTF-8 payloads instead of emitting lossy configuration. It counts them as `unsupported`.
Secrets with data are skipped with a message, because the data would be written in plain text. Select a Secret by its exact ID to import it, such as `--filter=secret_v1=apps/login` or `--filter=secret_v1_data=apps/login`, and protect the output. Secrets without data are imported as before.

#### Kubernetes 1.35–1.37 support window

This provider's native API policy is scoped to Kubernetes 1.35 through 1.37.
Every API resource discovered from the cluster is classified into exactly one
behavior class:

| Behavior class | Description | Example |
|---|---|---|
| First-class Terraform resource | Imported via the typed or dynamic Kubernetes client with a dedicated provider resource type (e.g. `kubernetes_deployment_v1`). | `apps/v1 Deployment`, `v1 Service`, `storage.k8s.io/v1 StorageClass` |
| Explicit native `kubernetes_manifest` selector | A native Kubernetes API that is explicitly allowlisted for manifest-backed import because no first-class provider type covers it. | `admissionregistration.k8s.io/v1 MutatingAdmissionPolicy`, `resource.k8s.io/v1 DeviceClass`, `apps/v1 ReplicaSet` |
| CRD/custom-resource manifest fallback | Manageable non-native APIs use `kubernetes_manifest` subject to the ownership and sensitive-resource exclusions above. | `example.com/v1 Widget`, `serving.knative.dev/v1 Service` |
| Runtime/controller-generated skip | Native APIs whose objects are created by kubelets, controllers, or drivers and should not become Terraform-owned configuration. | `resource.k8s.io/v1 ResourceSlice`, `certificates.k8s.io/v1 PodCertificateRequest`, `storage.k8s.io/v1 VolumeAttachment` |
| Policy skip | Native APIs that are manageable but intentionally not imported: either no Terraform provider type exists, or the API is outside the explicit manifest selector allowlist. | `events.k8s.io/v1 Event`, `coordination.k8s.io/v1 Lease`, `resource.k8s.io/v1alpha2 ResourceClass` |

**Why non-declarative resources are skipped:**
Resources like `PodCertificateRequest`, `ResourceSlice`, `PodSchedulingContext`,
`PodGroup`, `CompositePodGroup`, `IPAddress`, `ControllerRevision`,
`LeaseCandidate`, `CSINode`, and `VolumeAttachment` are generated at runtime by
kubelets, schedulers, CSI drivers, or controllers. Their specs contain ephemeral
proof material, node bindings, or scheduling state that would create noisy,
non-idempotent Terraform plans. `EvictionRequest` and `Eviction` objects are
imperative eviction intents and eviction-controller coordination state, so they
are skipped for the same reason. Importing them would not produce meaningful
infrastructure-as-code.

**Why token/request/action-style resources are not imported:**
Resources like `TokenRequest`, `TokenReview`, `SubjectAccessReview`,
`SelfSubjectAccessReview`, and `LocalSubjectAccessReview` are action-style APIs
that create ephemeral tokens or perform one-shot authorization checks. They do
not represent persistent cluster state and cannot be meaningfully managed as
Terraform resources. These are skipped because the Terraform provider does not
expose them as resource types and the native manifest policy does not allowlist
them.

**`--verbose` skip logging:**
Run with `--verbose` to see which native APIs are skipped and why. Two reason
strings are emitted:
- `"runtime/controller-generated native API is not importable as Terraform-managed configuration"` — for explicitly skipped generated resources.
- `"native API is outside the explicit manifest import policy"` — for manageable native APIs without typed client support that are not in the manifest allowlist.

Native APIs with typed client support but no registered Terraform provider type
(e.g. `Event`, `Lease`) are silently skipped without a verbose reason.

These behaviors are enforced by `TestKubernetes135To137APIDiscoveryMatrix`,
`TestVerboseSkipLoggingForNativeAPIs`, and `TestCRDManifestFallbackNotBroken`
in `providers/kubernetes/utils_test.go`.

Common supported resources include:

*   `annotations`
    * `kubernetes_annotations`
*   `admissionregistration.k8s.io/v1/mutatingadmissionpolicies`
    * `kubernetes_manifest`
*   `admissionregistration.k8s.io/v1/mutatingadmissionpolicybindings`
    * `kubernetes_manifest`
*   `admissionregistration.k8s.io/v1/validatingadmissionpolicybindings`
    * `kubernetes_manifest`
*   `apiservices`
    * `kubernetes_api_service_v1`
*   `apps/v1/replicasets`
    * `kubernetes_manifest`
    * Standalone ReplicaSets only; Deployment-owned ReplicaSets are ignored.
*   `certificatesigningrequests`
    * `kubernetes_certificate_signing_request_v1`
*   `certificates.k8s.io/v1/clustertrustbundles`
    * `kubernetes_manifest`
*   `certificates.k8s.io/v1beta1/clustertrustbundles`
    * `kubernetes_manifest`
*   `certificates.k8s.io/v1alpha1/clustertrustbundles`
    * `kubernetes_manifest`
*   `clusterroles`
    * `kubernetes_cluster_role_v1`
*   `clusterrolebindings`
    * `kubernetes_cluster_role_binding_v1`
*   `configmaps`
    * `kubernetes_config_map_v1`
*   `configmapdata`
    * `kubernetes_config_map_v1_data`
*   `cronjobs`
    * `kubernetes_cron_job_v1`
*   `csidrivers`
    * `kubernetes_csi_driver_v1`
*   `daemonsets`
    * `kubernetes_daemon_set_v1`
*   `defaultserviceaccounts`
    * `kubernetes_default_service_account_v1`
*   `deployments`
    * `kubernetes_deployment_v1`
*   `endpoints`
    * `kubernetes_endpoints_v1`
*   `endpointslices`
    * `kubernetes_endpoint_slice_v1`
*   `env`
    * `kubernetes_env`
*   discovered CRDs and custom resources
    * `kubernetes_manifest`
*   `flowcontrol.apiserver.k8s.io/v1/flowschemas`
    * `kubernetes_manifest`
*   `flowcontrol.apiserver.k8s.io/v1/prioritylevelconfigurations`
    * `kubernetes_manifest`
*   `flowcontrol.apiserver.k8s.io/v1beta3/flowschemas`
    * `kubernetes_manifest`
*   `horizontalpodautoscalers`
    * `kubernetes_horizontal_pod_autoscaler_v2`
    * `kubernetes_horizontal_pod_autoscaler_v2beta2`
*   `ingressclasses`
    * `kubernetes_ingress_class_v1`
*   `ingresses`
    * `kubernetes_ingress_v1`
*   `jobs`
    * `kubernetes_job_v1`
*   `labels`
    * `kubernetes_labels`
*   `limitranges`
    * `kubernetes_limit_range_v1`
*   `mutatingwebhookconfigurations`
    * `kubernetes_mutating_webhook_configuration_v1`
*   `namespaces`
    * `kubernetes_namespace_v1`
*   `networkpolicies`
    * `kubernetes_network_policy_v1`
*   `networking.k8s.io/v1/servicecidrs`
    * `kubernetes_manifest`
*   `networking.k8s.io/v1beta1/servicecidrs`
    * `kubernetes_manifest`
*   `nodetaints`
    * `kubernetes_node_taint`
*   `persistentvolumes`
    * `kubernetes_persistent_volume_v1`
*   `persistentvolumeclaims`
    * `kubernetes_persistent_volume_claim_v1`
*   `pods`
    * `kubernetes_pod_v1`
*   `v1/podtemplates`
    * `kubernetes_manifest`
*   `poddisruptionbudgets`
    * `kubernetes_pod_disruption_budget_v1`
*   `priorityclasses`
    * `kubernetes_priority_class_v1`
*   `replicationcontrollers`
    * `kubernetes_replication_controller_v1`
*   `resource.k8s.io/v1/deviceclasses`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1/devicetaintrules`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1/resourceclaims`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1/resourceclaimtemplates`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta2/deviceclasses`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta2/resourceclaims`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta2/resourceclaimtemplates`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta2/devicetaintrules`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta1/deviceclasses`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta1/resourceclaims`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1beta1/resourceclaimtemplates`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1alpha3/deviceclasses`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1alpha3/devicetaintrules`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1alpha3/resourceclaims`
    * `kubernetes_manifest`
*   `resource.k8s.io/v1alpha3/resourceclaimtemplates`
    * `kubernetes_manifest`
*   `resourcequotas`
    * `kubernetes_resource_quota_v1`
*   `roles`
    * `kubernetes_role_v1`
*   `rolebindings`
    * `kubernetes_role_binding_v1`
*   `runtimeclasses`
    * `kubernetes_runtime_class_v1`
*   `scheduling.k8s.io/v1beta1/workloads`
    * `kubernetes_manifest`
*   `scheduling.k8s.io/v1alpha3/workloads`
    * `kubernetes_manifest`
*   `scheduling.k8s.io/v1alpha2/workloads`
    * `kubernetes_manifest`
*   `scheduling.k8s.io/v1alpha1/workloads`
    * `kubernetes_manifest`
*   `secrets`
    * `kubernetes_secret_v1`
*   `secretdata`
    * `kubernetes_secret_v1_data`
*   `services`
    * `kubernetes_service_v1`
*   `serviceaccounts`
    * `kubernetes_service_account_v1`
*   `statefulsets`
    * `kubernetes_stateful_set_v1`
*   `storageclasses`
    * `kubernetes_storage_class_v1`
*   `storage.k8s.io/v1/volumeattributesclasses`
    * `kubernetes_manifest`
*   `storage.k8s.io/v1alpha1/volumeattributesclasses`
    * `kubernetes_manifest`
*   `storagemigration.k8s.io/v1/storageversionmigrations`
    * `kubernetes_manifest`
*   `storagemigration.k8s.io/v1beta1/storageversionmigrations`
    * `kubernetes_manifest`
*   `storagemigration.k8s.io/v1alpha1/storageversionmigrations`
    * `kubernetes_manifest`
*   `validatingadmissionpolicies`
    * `kubernetes_validating_admission_policy_v1`
*   `validatingwebhookconfigurations`
    * `kubernetes_validating_webhook_configuration_v1`
    
#### Known issues

* Terraform Kubernetes provider is rejecting resources with ":" characters in their names (as they don't meet DNS-1123), while it's allowed for certain types in Kubernetes, e.g. ClusterRoleBinding.
* Because Terraform flatmap uses "." to detect the keys for unflattening the maps, some keys with "." in their names are being considered as the maps.
* The provider hides labels and annotations under `*.kubernetes.io` that are not already in configuration, so settings such as `nginx.ingress.kubernetes.io/*` or `storageclass.kubernetes.io/is-default-class` are missing from generated configuration. Add the ones you author before recreating an object.
* The provider cannot represent a CronJob whose job template leaves `completions` or `parallelism` unset. It reads them as `0`, and `completions = 0` fails validation. Set both on the CronJob before importing it.
* Since the library assumes empty strings to be empty values (not "0"), there are some issues with optional integer keys that are restricted to be positive.
