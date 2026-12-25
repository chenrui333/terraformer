// SPDX-License-Identifier: Apache-2.0

package ownership

import (
	"encoding/json"
	"errors"

	strict "sigs.k8s.io/json"
)

func decodeReferences(spec json.RawMessage, dst any) error {
	problems, err := strict.UnmarshalStrict(spec, dst, strict.DisallowDuplicateFields)
	if err != nil || len(problems) != 0 {
		return errors.New("invalid External Secrets references")
	}
	return nil
}

// ExternalSecretReferences projects only Kubernetes object identifiers from
// offline input. Do not decode provider credentials, remote keys or templates.
func (e *Evidence) ExternalSecretReferences(kind, namespace, name string, spec json.RawMessage) error {
	if len(spec) == 0 {
		return nil
	}
	switch kind {
	case "ExternalSecret":
		type store struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		}
		type entry struct {
			SourceRef struct {
				StoreRef store `json:"storeRef"`
			} `json:"sourceRef"`
		}
		var refs struct {
			SecretStoreRef store   `json:"secretStoreRef"`
			Data           []entry `json:"data"`
			DataFrom       []entry `json:"dataFrom"`
			Target         struct {
				Name           string    `json:"name"`
				CreationPolicy string    `json:"creationPolicy"`
				Manifest       *struct{} `json:"manifest"`
			} `json:"target"`
		}
		if err := decodeReferences(spec, &refs); err != nil {
			return err
		}
		addStore := func(ref store) {
			switch ref.Kind {
			case "", "SecretStore":
				e.namespaced("secret-store", namespace, ref.Name)
			case "ClusterSecretStore":
				e.add("cluster-secret-store", ref.Name)
			}
		}
		addStore(refs.SecretStoreRef)
		for _, entries := range [][]entry{refs.Data, refs.DataFrom} {
			for _, item := range entries {
				addStore(item.SourceRef.StoreRef)
			}
		}
		if refs.Target.Manifest != nil {
			break // A custom manifest is not a generated Secret.
		}
		target := refs.Target.Name
		if target == "" {
			target = name
		}
		switch refs.Target.CreationPolicy {
		case "", "Owner", "Orphan":
			e.namespaced("target-secret", namespace, target)
		case "Merge":
			e.namespaced("merge-secret", namespace, target)
		}
	case "SecretStore", "ClusterSecretStore":
		var refs struct {
			Provider struct {
				AWS struct {
					Auth struct {
						JWT struct {
							ServiceAccountRef struct {
								Name      string `json:"name"`
								Namespace string `json:"namespace"`
							} `json:"serviceAccountRef"`
						} `json:"jwt"`
					} `json:"auth"`
				} `json:"aws"`
			} `json:"provider"`
		}
		if err := decodeReferences(spec, &refs); err != nil {
			return err
		}
		sa := refs.Provider.AWS.Auth.JWT.ServiceAccountRef
		if kind == "ClusterSecretStore" {
			namespace = sa.Namespace
		} else if sa.Namespace != "" && sa.Namespace != namespace {
			return nil
		}
		e.namespaced("service-account", namespace, sa.Name)
	}
	e.Relationships = sorted(e.Relationships)
	return nil
}
