// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	classNoImporter     = "no-importer"
	classRetired        = "service-retired-or-closed"
	classImportFormat   = "import-format-mismatch"
	classSecret         = "required-secret-or-write-only"
	classUnreadable     = "required-config-not-returned-by-read"
	classAction         = "action-or-runtime-data"
	classSingleton      = "account-or-organization-singleton"
	classDuplicateOwner = "duplicate-owner"
	classHighValue      = "safe-candidate-high-value"
	classLongTail       = "safe-candidate-long-tail"

	// Scanned classes follow from the provider source or schema alone, reviewed
	// ones from review.go, and unverified ones lack an upstream import test.
	confidenceHigh   = "high"
	confidenceMedium = "medium"
	confidenceLow    = "low"
)

var (
	resourceClasses = []string{
		classNoImporter, classRetired, classImportFormat, classSecret, classUnreadable,
		classAction, classSingleton, classDuplicateOwner, classHighValue, classLongTail,
	}
	documentedImportRe = regexp.MustCompile(`(?m)^[%$]\s*terraform import (aws_[a-z0-9_]+)\.\S+ (\S+)`)
	secretNameRe       = regexp.MustCompile(`password|secret`)
	// Import tests skip policy documents because AWS reorders their JSON.
	policyDocumentRe = regexp.MustCompile(`(^|_)policy(_document)?$`)
	listIndexRe      = regexp.MustCompile(`\.(\d+|%|#)(\.|$)`)
)

type classification struct {
	Resource   string `json:"resource"`
	Class      string `json:"class"`
	Evidence   string `json:"evidence"`
	Confidence string `json:"confidence"`
}

type schemaBlock struct {
	Attributes map[string]struct {
		Required  bool `json:"required"`
		Sensitive bool `json:"sensitive"`
		WriteOnly bool `json:"write_only"`
	} `json:"attributes"`
	BlockTypes map[string]struct {
		Block    schemaBlock `json:"block"`
		MinItems int         `json:"min_items"`
	} `json:"block_types"`
}

type requiredField struct {
	path   string
	secret bool
}

type classifier struct {
	sourceRoot  string
	source      map[string]*sourceResource
	schemas     map[string]schemaBlock
	implemented map[string]bool
	// aliases maps a factory position to an implemented type built by it.
	aliases  map[string]string
	reviewed map[string]reviewedClass
}

func newClassifier(sourceRoot, schemaPath string, implemented map[string]bool) (*classifier, error) {
	source, err := scanProviderSource(sourceRoot)
	if err != nil {
		return nil, err
	}
	schemas, err := parseSchemaBlocks(schemaPath)
	if err != nil {
		return nil, err
	}
	for resource := range schemas {
		if source[resource] == nil {
			return nil, fmt.Errorf("provider source %s does not register %s from the schema; use matching versions", sourceRoot, resource)
		}
	}
	c := &classifier{
		sourceRoot: sourceRoot, source: source, schemas: schemas, implemented: implemented,
		aliases: map[string]string{}, reviewed: reviewedClasses(),
	}
	for _, resource := range sortedKeys(implemented) {
		if scanned := source[resource]; scanned != nil {
			c.aliases[scanned.declaredAt] = resource
		}
	}
	return c, nil
}

func parseSchemaBlocks(path string) (map[string]schemaBlock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read provider schema: %w", err)
	}
	var schema struct {
		ProviderSchemas map[string]struct {
			ResourceSchemas map[string]struct {
				Block schemaBlock `json:"block"`
			} `json:"resource_schemas"`
		} `json:"provider_schemas"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		return nil, fmt.Errorf("decode provider schema: %w", err)
	}
	blocks := map[string]schemaBlock{}
	for address, provider := range schema.ProviderSchemas {
		if strings.HasSuffix(address, "/aws") {
			for resource, definition := range provider.ResourceSchemas {
				blocks[resource] = definition.Block
			}
		}
	}
	return blocks, nil
}

// classify assigns the first matching class. Blocking facts precede ownership
// judgments, which precede the safe candidates.
func (c *classifier) classify(resource string) (classification, error) {
	result, err := c.blocker(resource)
	if err != nil || result.Class != "" {
		return result, err
	}
	scanned, reviewed := c.source[resource], c.reviewed[resource]
	if scanned.singletonAt != "" {
		return classification{resource, classSingleton, scanned.singletonAt + " identity is only the account or region", confidenceHigh}, nil
	}
	if owner := c.aliases[scanned.declaredAt]; owner != "" {
		return classification{resource, classDuplicateOwner, scanned.declaredAt + " also implements " + owner, confidenceHigh}, nil
	}
	if reviewed.class != "" && (reviewed.owner == "" || c.implemented[reviewed.owner]) {
		reason := reviewed.reason
		if reviewed.owner != "" {
			reason += " " + reviewed.owner
		}
		return classification{resource, reviewed.class, scanned.declaredAt + " " + reason, confidenceMedium}, nil
	}
	if scanned.importVerifiedAt == "" {
		return classification{resource, classLongTail, scanned.importerAt + " importer has no acceptance test", confidenceLow}, nil
	}
	return classification{resource, classLongTail, scanned.importVerifiedAt + " import verified by acceptance test", confidenceMedium}, nil
}

// blocker returns the fact that makes a resource unimportable, or an empty class.
func (c *classifier) blocker(resource string) (classification, error) {
	scanned := c.source[resource]
	if scanned.importerAt == "" {
		return classification{resource, classNoImporter, scanned.declaredAt + " defines no importer", confidenceHigh}, nil
	}
	if scanned.deprecatedAt != "" {
		return classification{resource, classRetired, scanned.deprecatedAt + " deprecates the resource", confidenceHigh}, nil
	}
	if stage := lifecycleStage(resource, scanned.declaredAt); stage != "" {
		return classification{resource, classRetired, scanned.declaredAt + " " + stage, confidenceMedium}, nil
	}
	if reviewed := c.reviewed[resource]; reviewed.class == classImportFormat {
		return classification{resource, classImportFormat, scanned.importerAt + " " + reviewed.reason, confidenceMedium}, nil
	}
	documented, err := c.documentedParts(resource)
	if err != nil {
		return classification{}, err
	}
	if scanned.identityParts > 0 && documented > 0 && scanned.identityParts != documented {
		return classification{
			resource, classImportFormat,
			fmt.Sprintf("%s importer splits %d components, documentation shows %d", scanned.importerAt, scanned.identityParts, documented),
			confidenceHigh,
		}, nil
	}
	if field, evidence := c.unreadableField(resource); evidence != "" {
		class := classUnreadable
		if field.secret {
			class = classSecret
		}
		return classification{resource, class, evidence, confidenceHigh}, nil
	}
	if reviewed := c.reviewed[resource]; reviewed.class == classSecret {
		return classification{resource, classSecret, scanned.declaredAt + " " + reviewed.reason, confidenceMedium}, nil
	}
	return classification{resource, "", "", ""}, nil
}

// audit reports implemented types whose import the provider limits, and
// exclusions that claim a missing importer the provider now has.
func (c *classifier) audit(skipped []skipListEntry) ([]classification, error) {
	var findings []classification
	for _, resource := range sortedKeys(c.implemented) {
		if c.source[resource] == nil {
			findings = append(findings, classification{resource, "unknown-type", "the provider schema does not define this type", confidenceHigh})
			continue
		}
		result, err := c.blocker(resource)
		if err != nil {
			return nil, err
		}
		// Existing customers can still import from a service AWS has closed.
		if result.Class != "" && result.Class != classRetired {
			findings = append(findings, result)
		}
	}
	for _, entry := range skipped {
		scanned := c.source[entry.Resource]
		switch {
		case scanned == nil:
			findings = append(findings, classification{entry.Resource, "stale-exclusion", "the provider schema does not define this type", confidenceHigh})
		case entry.Status == "not-importable" && scanned.importerAt != "":
			findings = append(findings, classification{entry.Resource, "stale-exclusion", scanned.importerAt + " defines an importer", confidenceHigh})
		}
	}
	return findings, nil
}

func (c *classifier) documentedParts(resource string) (int, error) {
	path := filepath.Join(c.sourceRoot, "website", "docs", "r", strings.TrimPrefix(resource, "aws_")+".html.markdown")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read provider documentation: %w", err)
	}
	for _, example := range documentedImportRe.FindAllStringSubmatch(string(data), -1) {
		if example[1] == resource {
			return strings.Count(example[2], ",") + 1, nil
		}
	}
	return 0, nil
}

// unreadableField returns a required argument that an import cannot recover,
// preferring secrets because they rule out support permanently.
func (c *classifier) unreadableField(resource string) (requiredField, string) {
	scanned := c.source[resource]
	var found requiredField
	evidence := ""
	for _, field := range requiredFields(c.schemas[resource], "") {
		if recoveredFields[resource+"."+field.path] || evidence != "" && !field.secret {
			continue
		}
		block, _, _ := strings.Cut(field.path, ".")
		unset := scanned.readKnown && !scanned.readSets[block]
		ignoredPath, ignoredAt := scanned.ignoredByImportTest(field.path)
		reason := ""
		switch {
		case ignoredAt != "" && (unset || strings.Contains(ignoredPath, ".")):
			reason = ignoredAt + " import test ignores required " + field.path
		case ignoredAt != "" && !scanned.readKnown && !policyDocumentRe.MatchString(field.path):
			reason = ignoredAt + " import test ignores required " + field.path
		case scanned.importVerifiedAt == "" && (unset || scanned.readKnown && field.secret):
			reason = scanned.readAt + " Read does not recover required " + field.path
		}
		if reason != "" {
			found, evidence = field, reason
			if field.secret {
				break
			}
		}
	}
	return found, evidence
}

func (r *sourceResource) ignoredByImportTest(path string) (string, string) {
	for _, ignored := range sortedKeys(r.importIgnored) {
		normalized := listIndexRe.ReplaceAllString(ignored, "$2")
		if path == normalized || strings.HasPrefix(path, normalized+".") {
			return normalized, r.importIgnored[ignored]
		}
	}
	return "", ""
}

// requiredFields lists arguments every configuration must set. Arguments of an
// optional block are excluded because the block can be omitted.
func requiredFields(block schemaBlock, prefix string) []requiredField {
	var fields []requiredField
	for _, name := range sortedKeys(block.Attributes) {
		if attribute := block.Attributes[name]; attribute.Required {
			fields = append(fields, requiredField{
				path:   prefix + name,
				secret: attribute.Sensitive || attribute.WriteOnly || secretNameRe.MatchString(name),
			})
		}
	}
	for _, name := range sortedKeys(block.BlockTypes) {
		if nested := block.BlockTypes[name]; nested.MinItems > 0 {
			fields = append(fields, requiredField{path: prefix + name})
			fields = append(fields, requiredFields(nested.Block, prefix+name+".")...)
		}
	}
	return fields
}

func sortedKeys[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
