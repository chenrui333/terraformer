// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// The provider's computed object remains a faithful read. Only strip known
// controller bookkeeping from the desired manifest, in both config and state.
func normalizeManifest(r *terraformutils.Resource, group, kind string) error {
	var hash, finalizer string
	switch group + "/" + kind {
	case "karpenter.sh/NodePool":
		hash = "karpenter.sh/nodepool-hash"
	case "karpenter.k8s.aws/EC2NodeClass":
		hash = "karpenter.k8s.aws/ec2nodeclass-hash"
		finalizer = "karpenter.k8s.aws/termination"
	case "elbv2.k8s.aws/TargetGroupBinding":
		finalizer = "elbv2.k8s.aws/resources"
	case "gateway.networking.k8s.io/Gateway", "gateway.networking.k8s.io/GatewayClass",
		"gateway.networking.k8s.io/HTTPRoute", "gateway.networking.k8s.io/GRPCRoute",
		"gateway.networking.k8s.io/TCPRoute", "gateway.networking.k8s.io/TLSRoute", "gateway.networking.k8s.io/UDPRoute":
	default:
		return nil
	}
	manifest, _ := r.Item["manifest"].(map[string]any)
	metadata, _ := manifest["metadata"].(map[string]any)
	annotations, _ := metadata["annotations"].(map[string]any)
	before := len(annotations)
	delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
	if hash != "" {
		delete(annotations, hash)
		delete(annotations, hash+"-version")
	}
	if before > 0 && len(annotations) == 0 {
		delete(metadata, "annotations")
	}
	finalizers, _ := metadata["finalizers"].([]any)
	kept := slices.DeleteFunc(finalizers, func(v any) bool { return finalizer != "" && v == finalizer })
	if len(kept) != len(finalizers) {
		if len(kept) == 0 {
			delete(metadata, "finalizers")
		} else {
			metadata["finalizers"] = kept
		}
	} else if before == len(annotations) {
		return nil
	}
	state := r.InstanceState
	if len(state.TypedAttributes) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
		return fmt.Errorf("decode %s manifest state: %w", kind, err)
	}
	raw, err := tfcompat.MarshalDynamic(manifest)
	if err != nil {
		return fmt.Errorf("encode %s manifest: %w", kind, err)
	}
	attrs["manifest"] = raw
	raw, err = json.Marshal(attrs)
	if err != nil {
		return fmt.Errorf("encode %s manifest state: %w", kind, err)
	}
	state.SetTypedAttributes(raw)
	return nil
}
