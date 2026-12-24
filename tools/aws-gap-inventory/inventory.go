// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/chenrui333/terraformer/internal/unsupportedresources"
)

const awsProviderAddress = "registry.terraform.io/hashicorp/aws"

var (
	docsServiceRe            = regexp.MustCompile("^\\*\\s+`([^`]+)`")
	docsResourceRe           = regexp.MustCompile("^\\s+\\*\\s+`(aws_[^`]+)`")
	awsResourceRe            = regexp.MustCompile("^aws_[a-z0-9_]*[a-z0-9]$")
	resourceServiceOverrides = map[string]map[string][]string{
		"wafv2.go": {
			"aws_wafv2_web_acl_association": {"wafv2_regional"},
		},
	}
)

type options struct {
	awsDir         string
	docsPath       string
	format         string
	providerSchema string
	providerSource string
	skipListPath   string
}

type inventory struct {
	TerraformerTypes     int               `json:"terraformer_types"`
	DocsTypes            int               `json:"docs_types"`
	ProviderResources    []string          `json:"provider_resources,omitempty"`
	TerraformerResources []resourceRecord  `json:"terraformer_resources"`
	DocsResources        []resourceRecord  `json:"docs_resources"`
	SkippedResources     []skipListEntry   `json:"skipped_resources"`
	Families             []familyInventory `json:"families"`
	DocsAudit            docsAudit         `json:"docs_audit"`
	// Classes counts the classified gaps; it is only present with provider source.
	Classes     map[string]int   `json:"classes,omitempty"`
	GapClasses  []classification `json:"gap_classes,omitempty"`
	ImportAudit []classification `json:"import_audit,omitempty"`
}

type resourceRecord struct {
	Resource      string `json:"resource"`
	ServiceFamily string `json:"service_family"`
}

type familyInventory struct {
	ServiceFamily        string          `json:"service_family"`
	ProviderResources    []string        `json:"provider_resources,omitempty"`
	TerraformerResources []string        `json:"terraformer_resources"`
	SkippedResources     []skipListEntry `json:"skipped_resources,omitempty"`
	ProviderGaps         []string        `json:"provider_gaps,omitempty"`
}

type docsAudit struct {
	DocumentedButNotDetected []resourceRecord `json:"documented_but_not_detected"`
	DetectedButNotDocumented []resourceRecord `json:"detected_but_not_documented"`
}

type skipList struct {
	Version   int             `json:"version"`
	Resources []skipListEntry `json:"resources"`
}

type skipListEntry struct {
	Resource      string   `json:"resource"`
	ServiceFamily string   `json:"service_family"`
	Reason        string   `json:"reason"`
	Evidence      string   `json:"evidence,omitempty"`
	SourceNotes   string   `json:"source_notes,omitempty"`
	Status        string   `json:"status"`
	References    []string `json:"references,omitempty"`
}

type resourceFamilySet map[string]map[string]bool

func newResourceFamilySet() resourceFamilySet {
	return resourceFamilySet{}
}

func (s resourceFamilySet) add(resource string, serviceFamily string) {
	if s[resource] == nil {
		s[resource] = map[string]bool{}
	}
	s[resource][serviceFamily] = true
}

func (s resourceFamilySet) has(resource string, serviceFamily string) bool {
	return s[resource][serviceFamily]
}

func (s resourceFamilySet) records() []resourceRecord {
	records := []resourceRecord{}
	for resource, serviceFamilies := range s {
		for serviceFamily := range serviceFamilies {
			records = append(records, resourceRecord{Resource: resource, ServiceFamily: serviceFamily})
		}
	}
	sortRecords(records)
	return records
}

func (s resourceFamilySet) resourceSet() map[string]bool {
	resources := map[string]bool{}
	for resource := range s {
		resources[resource] = true
	}
	return resources
}

func (s resourceFamilySet) serviceFamilies(resource string) []string {
	serviceFamilies := []string{}
	for serviceFamily := range s[resource] {
		serviceFamilies = append(serviceFamilies, serviceFamily)
	}
	sort.Strings(serviceFamilies)
	return serviceFamilies
}

func buildInventory(opts options) (inventory, error) {
	docsResources, err := parseDocsResources(opts.docsPath)
	if err != nil {
		return inventory{}, err
	}

	terraformerResources, err := scanTerraformerResources(opts.awsDir)
	if err != nil {
		return inventory{}, err
	}

	skippedResources, err := readSkipList(opts.skipListPath)
	if err != nil {
		return inventory{}, err
	}

	var providerResources []string
	if opts.providerSchema != "" {
		providerResources, err = parseProviderSchema(opts.providerSchema)
		if err != nil {
			return inventory{}, err
		}
	}

	inv := inventory{
		TerraformerTypes:     len(terraformerResources),
		DocsTypes:            len(docsResources),
		ProviderResources:    providerResources,
		TerraformerResources: terraformerResources.records(),
		DocsResources:        docsResources.records(),
		SkippedResources:     skippedResources,
		DocsAudit:            compareDocs(terraformerResources, docsResources),
	}
	inv.Families = groupFamilies(providerResources, terraformerResources, docsResources, skippedResources)
	if opts.providerSource != "" {
		if opts.providerSchema == "" {
			return inventory{}, errors.New("classifying gaps requires a provider schema")
		}
		if err := classifyGaps(&inv, opts, terraformerResources.resourceSet()); err != nil {
			return inventory{}, err
		}
	}
	return inv, nil
}

func classifyGaps(inv *inventory, opts options, implemented map[string]bool) error {
	classifier, err := newClassifier(opts.providerSource, opts.providerSchema, implemented)
	if err != nil {
		return err
	}
	inv.Classes = map[string]int{}
	for _, family := range inv.Families {
		for _, resource := range family.ProviderGaps {
			result, err := classifier.classify(resource)
			if err != nil {
				return err
			}
			inv.GapClasses = append(inv.GapClasses, result)
			inv.Classes[result.Class]++
		}
	}
	sort.Slice(inv.GapClasses, func(i, j int) bool { return inv.GapClasses[i].Resource < inv.GapClasses[j].Resource })
	inv.ImportAudit, err = classifier.audit(inv.SkippedResources)
	return err
}

func parseDocsResources(path string) (resourceFamilySet, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open docs: %w", err)
	}
	defer file.Close()

	resources := newResourceFamilySet()
	service := ""
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if match := docsServiceRe.FindStringSubmatch(line); len(match) == 2 {
			service = match[1]
			continue
		}
		if match := docsResourceRe.FindStringSubmatch(line); len(match) == 2 && service != "" {
			resources.add(match[1], service)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan docs: %w", err)
	}
	return resources, nil
}

func scanTerraformerResources(awsDir string) (resourceFamilySet, error) {
	serviceByFile, err := servicesByFile(awsDir)
	if err != nil {
		return nil, err
	}

	resources := newResourceFamilySet()
	err = filepath.WalkDir(awsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// Registration and read-only inventory mention type names but
		// neither emits Terraform resources.
		if name := filepath.Base(path); name == "aws_provider.go" || name == "inventory.go" || strings.HasPrefix(name, "inventory_") {
			return nil
		}

		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(fileSet, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}

		serviceFamilies := serviceByFile[path]
		if len(serviceFamilies) == 0 {
			serviceFamilies = []string{fallbackServiceFamily(path)}
		}
		references := referenceLiteralPositions(file)
		prefixedKinds := prefixedKindPositions(file)
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if references[literal.Pos()] {
				return true
			}
			value, err := unquote(literal.Value)
			if prefixedKinds[literal.Pos()] {
				value = "aws_" + value
			}
			if err != nil || !awsResourceRe.MatchString(value) {
				return true
			}
			for _, family := range resourceServices(path, value, serviceFamilies) {
				resources.add(value, family)
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resources, nil
}

// prefixedKindPositions finds the kind argument in calls to a local helper that
// builds the type as "aws_"+kind.
func prefixedKindPositions(file *ast.File) map[token.Pos]bool {
	helpers := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		assignment, ok := node.(*ast.AssignStmt)
		if !ok || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
			return true
		}
		name, named := assignment.Lhs[0].(*ast.Ident)
		helper, ok := assignment.Rhs[0].(*ast.FuncLit)
		if !named || !ok || len(helper.Type.Params.List) == 0 || len(helper.Type.Params.List[0].Names) == 0 {
			return true
		}
		kind := helper.Type.Params.List[0].Names[0].Name
		ast.Inspect(helper.Body, func(node ast.Node) bool {
			if sum, ok := node.(*ast.BinaryExpr); ok && sum.Op == token.ADD {
				prefix, _ := stringLiteral(sum.X)
				if operand, ok := sum.Y.(*ast.Ident); ok && prefix == "aws_" && operand.Name == kind {
					helpers[name.Name] = true
				}
			}
			return true
		})
		return true
	})
	positions := map[token.Pos]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		if name, ok := call.Fun.(*ast.Ident); ok && helpers[name.Name] {
			positions[call.Args[0].Pos()] = true
		}
		return true
	})
	return positions
}

func referenceLiteralPositions(file *ast.File) map[token.Pos]bool {
	positions := map[token.Pos]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		// A case compares a type that another file can own.
		if clause, ok := node.(*ast.CaseClause); ok {
			for _, value := range clause.List {
				if literal, ok := value.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					positions[literal.Pos()] = true
				}
			}
			return true
		}
		kv, ok := node.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		literal, ok := kv.Key.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		positions[literal.Pos()] = true
		return true
	})
	return positions
}

func servicesByFile(awsDir string) (map[string][]string, error) {
	providerPath := filepath.Join(awsDir, "aws_provider.go")
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, providerPath, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("parse aws provider: %w", err)
	}

	serviceByGenerator := map[string][]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		// The extended catalog uses a map literal. Shared services populate
		// either catalog with individual indexed assignments.
		var name, value ast.Expr
		switch entry := node.(type) {
		case *ast.KeyValueExpr:
			name, value = entry.Key, entry.Value
		case *ast.AssignStmt:
			if entry.Tok != token.ASSIGN || len(entry.Lhs) != 1 || len(entry.Rhs) != 1 {
				return true
			}
			target, ok := entry.Lhs[0].(*ast.IndexExpr)
			if !ok {
				return true
			}
			name, value = target.Index, entry.Rhs[0]
		default:
			return true
		}
		key, ok := name.(*ast.BasicLit)
		if !ok || key.Kind != token.STRING {
			return true
		}
		service, err := unquote(key.Value)
		if err != nil {
			return true
		}
		for _, generator := range generatorNames(value) {
			serviceByGenerator[generator] = appendStringUnique(serviceByGenerator[generator], service)
		}
		return true
	})

	serviceByFile := map[string][]string{}
	err = filepath.WalkDir(awsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "aws_provider.go" {
			return nil
		}
		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		var receivers []string
		for _, declaration := range file.Decls {
			switch declaration := declaration.(type) {
			case *ast.GenDecl:
				if declaration.Tok != token.TYPE {
					continue
				}
				for _, spec := range declaration.Specs {
					typeSpec, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					serviceByFile[path] = appendStringsUnique(serviceByFile[path], serviceByGenerator[typeSpec.Name.Name]...)
				}
			case *ast.FuncDecl:
				serviceByFile[path] = appendStringsUnique(serviceByFile[path], serviceByGenerator[declaration.Name.Name]...)
				if declaration.Recv != nil {
					receiver := declaration.Recv.List[0].Type
					if ptr, ok := receiver.(*ast.StarExpr); ok {
						receiver = ptr.X
					}
					if id, ok := receiver.(*ast.Ident); ok {
						receivers = appendStringsUnique(receivers, serviceByGenerator[id.Name]...)
					}
				}
			default:
				continue
			}
		}
		// A generator can implement child discovery in a separate file.
		// Prefer explicit registrations over incidental helper receivers.
		if len(serviceByFile[path]) == 0 && len(receivers) == 1 {
			serviceByFile[path] = receivers
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return serviceByFile, nil
}

func generatorNames(expr ast.Expr) []string {
	var names []string
	ast.Inspect(expr, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.CompositeLit:
			if ident, ok := value.Type.(*ast.Ident); ok && strings.HasSuffix(ident.Name, "Generator") {
				names = append(names, ident.Name)
			}
		case *ast.CallExpr:
			if ident, ok := value.Fun.(*ast.Ident); ok && strings.HasPrefix(ident.Name, "New") && strings.HasSuffix(ident.Name, "Generator") {
				names = append(names, ident.Name)
			}
		}
		return true
	})
	return names
}

func resourceServices(path string, resource string, serviceFamilies []string) []string {
	if overrides := resourceServiceOverrides[filepath.Base(path)]; len(overrides) > 0 {
		if services := overrides[resource]; len(services) > 0 {
			return services
		}
	}
	return serviceFamilies
}

func appendStringsUnique(values []string, additions ...string) []string {
	for _, addition := range additions {
		values = appendStringUnique(values, addition)
	}
	return values
}

func appendStringUnique(values []string, addition string) []string {
	if addition == "" {
		return values
	}
	for _, value := range values {
		if value == addition {
			return values
		}
	}
	return append(values, addition)
}

func fallbackServiceFamily(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".go")
}

func parseProviderSchema(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read provider schema: %w", err)
	}

	var schema struct {
		ProviderSchemas map[string]struct {
			ResourceSchemas map[string]json.RawMessage `json:"resource_schemas"`
		} `json:"provider_schemas"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		return nil, fmt.Errorf("decode provider schema: %w", err)
	}

	resourceSet := map[string]bool{}
	for providerAddress, provider := range schema.ProviderSchemas {
		if providerAddress != awsProviderAddress && !strings.HasSuffix(providerAddress, "/aws") {
			continue
		}
		for resource := range provider.ResourceSchemas {
			if awsResourceRe.MatchString(resource) {
				resourceSet[resource] = true
			}
		}
	}
	resources := sortedKeys(resourceSet)
	if len(resources) == 0 {
		return nil, fmt.Errorf("provider schema %s did not contain AWS resource schemas", path)
	}
	return resources, nil
}

func readSkipList(path string) ([]skipListEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read skip-list: %w", err)
	}
	var list skipList
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("decode skip-list: %w", err)
	}
	if list.Version != 1 {
		return nil, fmt.Errorf("unsupported skip-list version %d", list.Version)
	}
	type skipListIdentity struct {
		resource      string
		serviceFamily string
	}
	seen := make(map[skipListIdentity]struct{}, len(list.Resources))
	for i, entry := range list.Resources {
		if strings.TrimSpace(entry.Resource) == "" {
			return nil, fmt.Errorf("skip-list resource %d is missing resource", i)
		}
		if strings.TrimSpace(entry.ServiceFamily) == "" {
			return nil, fmt.Errorf("skip-list resource %d is missing service_family", i)
		}
		if strings.TrimSpace(entry.Reason) == "" {
			return nil, fmt.Errorf("skip-list resource %d is missing reason", i)
		}
		if strings.TrimSpace(entry.Status) == "" {
			return nil, fmt.Errorf("skip-list resource %d is missing status", i)
		}
		if strings.TrimSpace(entry.Evidence) == "" && strings.TrimSpace(entry.SourceNotes) == "" {
			return nil, fmt.Errorf("skip-list resource %q requires evidence or source_notes", entry.Resource)
		}
		if !awsResourceRe.MatchString(entry.Resource) {
			return nil, fmt.Errorf("skip-list resource %d has invalid resource %q", i, entry.Resource)
		}
		if !unsupportedresources.IsValidStatus(entry.Status) {
			return nil, fmt.Errorf("skip-list resource %q has invalid status %q, want one of %v", entry.Resource, entry.Status, unsupportedresources.Statuses())
		}
		for referenceIndex, reference := range entry.References {
			if strings.TrimSpace(reference) == "" {
				return nil, fmt.Errorf("skip-list resource %q has empty reference at index %d", entry.Resource, referenceIndex)
			}
		}
		identity := skipListIdentity{resource: entry.Resource, serviceFamily: entry.ServiceFamily}
		if _, exists := seen[identity]; exists {
			return nil, fmt.Errorf("skip-list has duplicate resource %q in service family %q", entry.Resource, entry.ServiceFamily)
		}
		seen[identity] = struct{}{}
	}
	sort.Slice(list.Resources, func(i, j int) bool {
		if list.Resources[i].ServiceFamily == list.Resources[j].ServiceFamily {
			return list.Resources[i].Resource < list.Resources[j].Resource
		}
		return list.Resources[i].ServiceFamily < list.Resources[j].ServiceFamily
	})
	return list.Resources, nil
}

func compareDocs(terraformerResources, docsResources resourceFamilySet) docsAudit {
	audit := docsAudit{}
	for _, record := range docsResources.records() {
		if !terraformerResources.has(record.Resource, record.ServiceFamily) {
			audit.DocumentedButNotDetected = append(audit.DocumentedButNotDetected, record)
		}
	}
	for _, record := range terraformerResources.records() {
		if !docsResources.has(record.Resource, record.ServiceFamily) {
			audit.DetectedButNotDocumented = append(audit.DetectedButNotDocumented, record)
		}
	}
	sortRecords(audit.DocumentedButNotDetected)
	sortRecords(audit.DetectedButNotDocumented)
	return audit
}

func groupFamilies(providerResources []string, terraformerResources, docsResources resourceFamilySet, skippedResources []skipListEntry) []familyInventory {
	terraformerSet := terraformerResources.resourceSet()
	skipSet := map[string]skipListEntry{}
	for _, resource := range skippedResources {
		skipSet[resource.Resource] = resource
	}

	families := map[string]*familyInventory{}
	for _, record := range terraformerResources.records() {
		family := familyEntry(families, record.ServiceFamily)
		family.TerraformerResources = append(family.TerraformerResources, record.Resource)
	}
	for _, resource := range providerResources {
		for _, service := range serviceFamilies(resource, docsResources, terraformerResources, skipSet) {
			family := familyEntry(families, service)
			family.ProviderResources = append(family.ProviderResources, resource)
			if !terraformerSet[resource] && skipSet[resource].Resource == "" {
				family.ProviderGaps = append(family.ProviderGaps, resource)
			}
		}
	}
	for _, resource := range skippedResources {
		family := familyEntry(families, resource.ServiceFamily)
		family.SkippedResources = append(family.SkippedResources, resource)
	}

	result := make([]familyInventory, 0, len(families))
	for _, family := range families {
		sort.Strings(family.ProviderResources)
		sort.Strings(family.TerraformerResources)
		sort.Strings(family.ProviderGaps)
		sort.Slice(family.SkippedResources, func(i, j int) bool {
			return family.SkippedResources[i].Resource < family.SkippedResources[j].Resource
		})
		result = append(result, *family)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].ServiceFamily < result[j].ServiceFamily
	})
	return result
}

func familyEntry(families map[string]*familyInventory, service string) *familyInventory {
	if service == "" {
		service = "unknown"
	}
	if _, ok := families[service]; !ok {
		families[service] = &familyInventory{ServiceFamily: service}
	}
	return families[service]
}

func serviceFamilies(resource string, docsResources, terraformerResources resourceFamilySet, skipSet map[string]skipListEntry) []string {
	if services := terraformerResources.serviceFamilies(resource); len(services) > 0 {
		return services
	}
	if services := docsResources.serviceFamilies(resource); len(services) > 0 {
		return services
	}
	if skip := skipSet[resource]; skip.ServiceFamily != "" {
		return []string{skip.ServiceFamily}
	}
	return []string{guessAWSService(resource)}
}

func guessAWSService(resource string) string {
	name := strings.TrimPrefix(resource, "aws_")
	parts := strings.Split(name, "_")
	if len(parts) == 0 || parts[0] == "" {
		return "unknown"
	}
	if len(parts) >= 2 {
		switch parts[0] + "_" + parts[1] {
		case "cloudwatch_log":
			return "logs"
		case "ec2_transit":
			return "transit_gateway"
		case "elastic_beanstalk":
			return "elastic_beanstalk"
		case "kinesis_firehose":
			return "firehose"
		case "network_acl":
			return "nacl"
		case "nat_gateway":
			return "nat"
		case "sfn_activity", "sfn_state":
			return "sfn"
		}
	}
	switch parts[0] {
	case "lb":
		return "alb"
	case "volume":
		return "ebs"
	case "instance":
		return "ec2_instance"
	case "internet":
		return "igw"
	case "main":
		return "route_table"
	case "organizations":
		return "organization"
	case "route53":
		return "route53"
	case "route":
		return "route_table"
	case "vpn":
		return "vpn_connection"
	}
	return parts[0]
}

func writeJSON(writer io.Writer, inv inventory) error {
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(inv)
}

func writeMarkdown(writer io.Writer, inv inventory, providerSchema string) error {
	var buffer bytes.Buffer
	buffer.WriteString("# AWS Provider Gap Inventory\n\n")
	buffer.WriteString("| Source | Count |\n")
	buffer.WriteString("| --- | ---: |\n")
	fmt.Fprintf(&buffer, "| Terraformer detected resources | %d |\n", inv.TerraformerTypes)
	fmt.Fprintf(&buffer, "| docs/aws.md resources | %d |\n", inv.DocsTypes)
	if providerSchema == "" {
		buffer.WriteString("| Terraform AWS provider resources | not supplied |\n")
	} else {
		fmt.Fprintf(&buffer, "| Terraform AWS provider resources | %d |\n", len(inv.ProviderResources))
	}
	fmt.Fprintf(&buffer, "| Skip-list resources | %d |\n\n", len(inv.SkippedResources))

	buffer.WriteString("## Docs Audit\n\n")
	writeRecordList(&buffer, "Documented in docs/aws.md but not detected in AWS provider code", inv.DocsAudit.DocumentedButNotDetected)
	writeRecordList(&buffer, "Detected in AWS provider code but missing from docs/aws.md", inv.DocsAudit.DetectedButNotDocumented)

	buffer.WriteString("## Service Families\n\n")
	buffer.WriteString("| Service family | Provider | Terraformer | Skipped | Gap |\n")
	buffer.WriteString("| --- | ---: | ---: | ---: | ---: |\n")
	for _, family := range inv.Families {
		providerCount := "-"
		gapCount := "-"
		if providerSchema != "" {
			providerCount = fmt.Sprintf("%d", len(family.ProviderResources))
			gapCount = fmt.Sprintf("%d", len(family.ProviderGaps))
		}
		fmt.Fprintf(&buffer, "| %s | %s | %d | %d | %s |\n",
			family.ServiceFamily,
			providerCount,
			len(family.TerraformerResources),
			len(family.SkippedResources),
			gapCount,
		)
	}
	buffer.WriteString("\n")

	if inv.Classes != nil {
		buffer.WriteString("## Gap Classes\n\n| Class | Count |\n| --- | ---: |\n")
		for _, class := range resourceClasses {
			fmt.Fprintf(&buffer, "| %s | %d |\n", class, inv.Classes[class])
		}
		fmt.Fprintf(&buffer, "| Total | %d |\n\n", len(inv.GapClasses))
		writeClassifications(&buffer, "Import audit", inv.ImportAudit)
		writeClassifications(&buffer, "Classified gaps", inv.GapClasses)
	}

	for _, family := range inv.Families {
		fmt.Fprintf(&buffer, "### %s\n\n", family.ServiceFamily)
		writeStringList(&buffer, "Terraformer resources", family.TerraformerResources)
		if providerSchema != "" {
			writeStringList(&buffer, "Terraform provider gaps", family.ProviderGaps)
		}
		writeSkipList(&buffer, family.SkippedResources)
	}

	_, err := writer.Write(buffer.Bytes())
	return err
}

func writeRecordList(buffer *bytes.Buffer, title string, records []resourceRecord) {
	fmt.Fprintf(buffer, "### %s\n\n", title)
	if len(records) == 0 {
		buffer.WriteString("_None._\n\n")
		return
	}
	for _, record := range records {
		fmt.Fprintf(buffer, "- `%s` (%s)\n", record.Resource, record.ServiceFamily)
	}
	buffer.WriteString("\n")
}

func writeClassifications(buffer *bytes.Buffer, title string, values []classification) {
	fmt.Fprintf(buffer, "### %s\n\n", title)
	if len(values) == 0 {
		buffer.WriteString("_None._\n\n")
		return
	}
	for _, value := range values {
		fmt.Fprintf(buffer, "- `%s` (%s, %s): %s\n", value.Resource, value.Class, value.Confidence, value.Evidence)
	}
	buffer.WriteString("\n")
}

func writeTSV(writer io.Writer, inv inventory) error {
	var buffer bytes.Buffer
	buffer.WriteString("resource\tclass\tevidence\tconfidence\n")
	for _, value := range inv.GapClasses {
		fmt.Fprintf(&buffer, "%s\t%s\t%s\t%s\n", value.Resource, value.Class, value.Evidence, value.Confidence)
	}
	_, err := writer.Write(buffer.Bytes())
	return err
}

func writeStringList(buffer *bytes.Buffer, title string, values []string) {
	fmt.Fprintf(buffer, "#### %s\n\n", title)
	if len(values) == 0 {
		buffer.WriteString("_None._\n\n")
		return
	}
	for _, value := range values {
		fmt.Fprintf(buffer, "- `%s`\n", value)
	}
	buffer.WriteString("\n")
}

func writeSkipList(buffer *bytes.Buffer, values []skipListEntry) {
	buffer.WriteString("#### Skipped resources\n\n")
	if len(values) == 0 {
		buffer.WriteString("_None._\n\n")
		return
	}
	for _, value := range values {
		fmt.Fprintf(buffer, "- `%s` (%s): %s\n", value.Resource, value.Status, value.Reason)
	}
	buffer.WriteString("\n")
}

func sortRecords(records []resourceRecord) {
	sort.Slice(records, func(i, j int) bool {
		if records[i].ServiceFamily == records[j].ServiceFamily {
			return records[i].Resource < records[j].Resource
		}
		return records[i].ServiceFamily < records[j].ServiceFamily
	})
}

func unquote(value string) (string, error) {
	var out string
	if err := json.Unmarshal([]byte(value), &out); err != nil {
		return "", err
	}
	return out, nil
}
