// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/providers/gcp/migration"
	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/storage/v1"
)

const gcsMemberType = "google_storage_bucket_iam_member"

var errGCSOwnership = errors.New("gcs: incompatible bucket access ownership or identity; regenerate in a clean directory using IAM members only and reconcile existing state before applying (see docs/gcp.md)")

type gcsResources struct {
	bucket, members, notifications bool
	memberBuckets                  map[string]bool
}

func retiredGCSResource(name string) bool {
	switch name {
	case "google_storage_bucket_iam_policy", "google_storage_bucket_iam_binding", "google_storage_bucket_acl", "google_storage_default_object_acl":
		return true
	}
	return false
}

func gcsSelection(filters []terraformutils.ResourceFilter) (gcsResources, error) {
	var selected gcsResources
	for _, filter := range filters {
		name := "google_" + strings.TrimPrefix(filter.ServiceName, "google_")
		if retiredGCSResource(name) {
			return selected, errGCSOwnership
		}
		switch name {
		case "google_storage_bucket":
			selected.bucket = true
		case "google_storage_notification":
			selected.notifications = true
		case gcsMemberType:
			selected.members = true
			if filter.FieldPath == "id" {
				if selected.memberBuckets == nil {
					selected.memberBuckets = make(map[string]bool)
				}
				for _, id := range filter.AcceptableValues {
					path, ok := strings.CutPrefix(id, "b/")
					bucket, grant, _ := strings.Cut(path, "/")
					if !ok || bucket == "" || !strings.Contains("/"+grant, "/roles/") {
						return selected, errGCSOwnership
					}
					selected.memberBuckets[bucket] = true
				}
			}
		}
	}
	if !selected.bucket && !selected.members && !selected.notifications {
		selected = gcsResources{bucket: true, members: true, notifications: true}
	}
	return selected, nil
}

// The Google v8.12 IAM importer normalizes the identity portion of ordinary
// principals but preserves case for federated identifiers and special members.
// Keep the substring checks in sync with tpgresource.IamPrincipalIsCaseSensitive:
// the state ID must also match the provider's import fallback.
func gcsPrincipal(member string) string {
	kind, value, ok := strings.Cut(member, ":")
	if !ok || strings.Contains(member, "allAuthenticatedUsers") || strings.Contains(member, "allUsers") {
		return member
	}
	switch kind {
	case "principalSet", "principal", "principalHierarchy":
		return member
	case "iamMember":
		return kind + ":" + gcsPrincipal(value)
	}
	return kind + ":" + strings.ToLower(value)
}

// Terraform's import argument is space-separated; provider state uses slashes
// and the complete condition, not just its title (tpgiamresource.iamMemberImport).
func gcsMemberID(attrs map[string]string) string {
	return iamMemberID("b/"+strings.TrimPrefix(attrs["bucket"], "b/"), attrs)
}

func iamMemberID(parent string, attrs map[string]string) string {
	id := parent + "/" + attrs["role"] + "/" + gcsPrincipal(attrs["member"])
	if attrs["condition.#"] == "1" {
		id += "/" + attrs["condition.0.title"] + "/" + attrs["condition.0.description"] + "/" + attrs["condition.0.expression"]
	}
	return id
}

func (g *GcsGenerator) createBucketIAMResources(ctx context.Context, client *storage.Service, bucket *storage.Bucket) ([]terraformutils.Resource, error) {
	policy, err := client.Buckets.GetIamPolicy(bucket.Name).OptionsRequestedPolicyVersion(3).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("get gcs bucket IAM policy for %s: %w", bucket.Name, err)
	}
	grants := newIAMGrants(bucket.Name, "bucket", gcsMemberType, g.ProviderName)
	for _, binding := range policy.Bindings {
		if strings.HasPrefix(binding.Role, "roles/storage.legacy") {
			continue
		}
		var condition iamCondition
		if c := binding.Condition; c != nil {
			condition = iamCondition{present: true, title: c.Title, description: c.Description, expression: c.Expression}
		}
		for _, member := range binding.Members {
			if err := grants.add(binding.Role, member, condition); err != nil {
				return nil, err
			}
		}
	}
	return grants.resources, nil
}

type iamCondition struct {
	present                        bool
	title, description, expression string
}

type iamGrantKey struct{ role, member, title string }

type iamGrants struct {
	name, field, kind, provider string
	seen                        map[iamGrantKey]string
	resources                   []terraformutils.Resource
}

func newIAMGrants(name, field, kind, provider string) iamGrants {
	return iamGrants{name: name, field: field, kind: kind, provider: provider, seen: make(map[iamGrantKey]string)}
}

func (g *iamGrants) add(role, member string, condition iamCondition) error {
	if role == "" || strings.Contains(role, "_withcond_") || (condition.present && (condition.title == "" || condition.expression == "")) {
		return fmt.Errorf("incomplete IAM binding for %s %s", g.field, g.name)
	}
	if member == "" || strings.HasPrefix(member, "deleted:") {
		return nil
	}
	parent := g.name
	if g.field == "bucket" {
		parent = "b/" + parent
	}
	attrs := map[string]string{g.field: g.name, "role": role, "member": member}
	importID := parent + " " + role + " " + member
	if condition.present {
		attrs["condition.#"] = "1"
		attrs["condition.0.title"] = condition.title
		attrs["condition.0.description"] = condition.description
		attrs["condition.0.expression"] = condition.expression
		importID += " " + condition.title
	}
	// The importer selects a condition by title. Distinct conditions sharing
	// that title for the same role and principal cannot be imported safely.
	id := iamMemberID(parent, attrs)
	key := iamGrantKey{role, gcsPrincipal(member), condition.title}
	if previous, ok := g.seen[key]; ok {
		if previous != id {
			return fmt.Errorf("ambiguous IAM condition title for %s %s", g.field, g.name)
		}
		return nil
	}
	g.seen[key] = id
	// A literal -0040- and an escaped @ otherwise collide after sanitization.
	label := fmt.Sprintf("%s-%x", g.name, sha256.Sum256([]byte(id)))
	resource := terraformutils.NewResource(id, label, g.kind, g.provider, attrs, nil, nil)
	resource.InstanceState.Meta = map[string]interface{}{"import_id": importID}
	g.resources = append(g.resources, resource)
	return nil
}

// Ordinary resource values are written with quoteRawHCLString, unlike
// manifest values. Escape the config once and leave provider state untouched.
var gcsLiteral = strings.NewReplacer("${", "$${", "%{", "%%{")

func (g *GcsGenerator) PostConvertHook() error {
	return escapeIAMMembers(g.Resources, gcsMemberType)
}

func escapeIAMMembers(resources []terraformutils.Resource, kind string) error {
	for _, r := range resources {
		if r.InstanceInfo.Type != kind {
			continue
		}
		if member, ok := r.Item["member"].(string); ok {
			r.Item["member"] = gcsLiteral.Replace(member)
		}
		conditions, _ := r.Item["condition"].([]interface{})
		for _, block := range conditions {
			condition, _ := block.(map[string]interface{})
			for k, v := range condition {
				if text, ok := v.(string); ok {
					condition[k] = gcsLiteral.Replace(text)
				}
			}
		}
	}
	return nil
}

func gcsConditionMatches(attrs map[string]string, item interface{}) bool {
	blocks, ok := item.([]interface{})
	if !ok && item != nil {
		return false
	}
	switch attrs["condition.#"] {
	case "", "0":
		return len(blocks) == 0
	case "1":
		if len(blocks) != 1 || attrs["condition.0.title"] == "" || attrs["condition.0.expression"] == "" {
			return false
		}
		condition, _ := blocks[0].(map[string]interface{})
		for _, field := range []string{"title", "expression", "description"} {
			value, exists := condition[field]
			if !exists && field == "description" {
				value = ""
			}
			if value != gcsLiteral.Replace(attrs["condition.0."+field]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// ValidateImportPlan covers both direct output and saved plans, which bypass
// discovery. Check service keys and individual types even for regrouped rows.
func (GCPProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	ids := make(map[string]bool)
	labels := make(map[string]bool)
	for service, resources := range services {
		if err := migration.CheckSelector(service); err != nil {
			return err
		}
		for _, r := range resources {
			if r.InstanceInfo == nil {
				return errors.New("google: missing resource information in plan")
			}
			if err := migration.CheckSelector(r.InstanceInfo.Type); err != nil {
				return err
			}
			if retiredGCSResource(r.InstanceInfo.Type) {
				return errGCSOwnership
			}
			if r.InstanceInfo.Type == "google_"+iamMember {
				if r.InstanceState == nil {
					return errors.New("iam: missing member state")
				}
				attrs := r.InstanceState.Attributes
				if attrs["project"] == "" || attrs["role"] == "" || attrs["member"] == "" ||
					r.InstanceState.ID != iamMemberID(attrs["project"], attrs) || r.Item["project"] != attrs["project"] ||
					r.Item["role"] != attrs["role"] || r.Item["member"] != gcsLiteral.Replace(attrs["member"]) ||
					!gcsConditionMatches(attrs, r.Item["condition"]) {
					return errors.New("iam: incompatible project grant; regenerate the import and reconcile existing state (see docs/gcp.md)")
				}
				continue
			}
			if r.InstanceInfo.Type != gcsMemberType {
				continue
			}
			if r.InstanceState == nil || ids[r.InstanceState.ID] || labels[r.ResourceName] {
				return errGCSOwnership
			}
			attrs := r.InstanceState.Attributes
			if attrs["bucket"] == "" || attrs["role"] == "" || attrs["member"] == "" || r.InstanceState.ID != gcsMemberID(attrs) {
				return errGCSOwnership
			}
			if r.Item["bucket"] != attrs["bucket"] || r.Item["role"] != attrs["role"] ||
				r.Item["member"] != gcsLiteral.Replace(attrs["member"]) || !gcsConditionMatches(attrs, r.Item["condition"]) {
				return errGCSOwnership
			}
			ids[r.InstanceState.ID] = true
			labels[r.ResourceName] = true
		}
	}
	return nil
}
