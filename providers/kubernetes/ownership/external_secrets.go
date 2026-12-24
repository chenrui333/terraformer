// SPDX-License-Identifier: Apache-2.0

package ownership

import "encoding/json"

// ExternalSecretReferences projects only Kubernetes object identifiers from
// offline input. Do not decode provider credentials, remote keys or templates.
func (e *Evidence) ExternalSecretReferences(kind, namespace, name string, spec json.RawMessage) error {
	if len(spec) == 0 {
		return nil
	}
	switch kind {
	case "ExternalSecret":
		var refs struct {
			SecretStoreRef struct{ Kind, Name string }
			Target         struct{ Name, CreationPolicy string }
		}
		if err := json.Unmarshal(spec, &refs); err != nil {
			return err
		}
		switch refs.SecretStoreRef.Kind {
		case "", "SecretStore":
			e.namespaced("secret-store", namespace, refs.SecretStoreRef.Name)
		case "ClusterSecretStore":
			e.add("cluster-secret-store", refs.SecretStoreRef.Name)
		}
		if refs.Target.CreationPolicy != "None" {
			target := refs.Target.Name
			if target == "" {
				target = name
			}
			e.namespaced("target-secret", namespace, target)
		}
	case "SecretStore", "ClusterSecretStore":
		var refs struct {
			Provider struct {
				AWS struct {
					Auth struct {
						JWT struct {
							ServiceAccountRef struct{ Name, Namespace string }
						}
					}
				}
			}
		}
		if err := json.Unmarshal(spec, &refs); err != nil {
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
