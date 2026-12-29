// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	cisCustomRules  = "http_request_firewall_custom"
	cisManagedRules = "http_request_firewall_managed"
	cisRateLimits   = "http_ratelimit"
)

// The provider has three types for the same rules. Each ruleset uses one of
// them, so that no rule is managed twice:
//   - An entry point, which is what users edit, is identified by its phase. Only
//     this type can create it, and removing it from Terraform deletes no rules.
//   - Other rulesets of the user are identified by their ID.
//   - If a ruleset has rules that neither type can express, such as rate limits,
//     every rule that the third type can express is a resource.
var cisRulesetTypes = []string{"cis_ruleset", "cis_ruleset_entrypoint_version", "cis_ruleset_rule"}

type cisRuleset struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	Phase       string            `json:"phase"`
	Description string            `json:"description"`
	Rules       []json.RawMessage `json:"rules"`

	rules []cisRule
}

// cisRule has every field that the provider can write, and those that an update
// does not need. The SDK drops rate limits, and any field that it does not know.
type cisRule struct {
	ID               string               `json:"id"`
	Action           string               `json:"action"`
	ActionParameters *cisActionParameters `json:"action_parameters"`
	Description      string               `json:"description"`
	Enabled          *bool                `json:"enabled"`
	Expression       string               `json:"expression"`
	Ref              string               `json:"ref"`
	RateLimit        *cisRateLimit        `json:"ratelimit"`
	Logging          *struct {
		Enabled *bool `json:"enabled"`
	} `json:"logging"`

	Categories  json.RawMessage `json:"categories"`
	LastUpdated json.RawMessage `json:"last_updated"`
	Version     json.RawMessage `json:"version"`

	unknown   bool // it has a field that is not in this list
	supported bool // at least ibm_cis_ruleset_rule can express it
}

type cisActionParameters struct {
	ID        string              `json:"id"`
	Version   string              `json:"version"`
	Ruleset   string              `json:"ruleset"`
	Rulesets  []string            `json:"rulesets"`
	Phases    []string            `json:"phases"`
	Products  []string            `json:"products"`
	Rules     map[string][]string `json:"rules"`
	Overrides *cisOverrides       `json:"overrides"`
	Response  *struct {
		Content     string `json:"content"`
		ContentType string `json:"content_type"`
		StatusCode  int64  `json:"status_code"`
	} `json:"response"`
}

type cisOverrides struct {
	Action           string        `json:"action"`
	Enabled          *bool         `json:"enabled"`
	SensitivityLevel string        `json:"sensitivity_level"`
	Rules            []cisOverride `json:"rules"`
	Categories       []cisOverride `json:"categories"`
}

type cisOverride struct {
	ID               string `json:"id"`
	Category         string `json:"category"`
	Action           string `json:"action"`
	Enabled          *bool  `json:"enabled"`
	SensitivityLevel string `json:"sensitivity_level"`
	ScoreThreshold   int64  `json:"score_threshold"`
}

type cisRateLimit struct {
	Characteristics    []string `json:"characteristics"`
	CountingExpression string   `json:"counting_expression"`
	MitigationTimeout  int64    `json:"mitigation_timeout"`
	Period             int64    `json:"period"`
	RequestsPerPeriod  int64    `json:"requests_per_period"`
	RequestsToOrigin   bool     `json:"requests_to_origin"`
}

// A cisScope is one CIS instance, or one of its domains.
type cisScope struct {
	service   *core.BaseService
	crn       string
	zone      string // empty for the instance
	name      string // distinguishes the scope in addresses
	dependsOn []string
	seen      map[string]bool // rulesets of the instance, which a domain can list too
	oldLimits bool            // ibm_cis_rate_limit owns the rate limits
}

func (s *cisScope) get(path, cursor string, result any) (*core.DetailedResponse, error) {
	parameters := map[string]string{"crn": s.crn}
	base := "/v1/{crn}/rulesets"
	if s.zone != "" {
		base = "/v1/{crn}/zones/{zone}/rulesets"
		parameters["zone"] = s.zone
	}
	builder := core.NewRequestBuilder(core.GET)
	if _, err := builder.ResolveRequestURL(s.service.Options.URL, base+path, parameters); err != nil {
		return nil, err
	}
	builder.AddHeader("Accept", "application/json")
	if cursor != "" {
		builder.AddQuery("cursor", cursor)
	}
	request, err := builder.Build()
	if err != nil {
		return nil, err
	}
	return s.service.Request(request, result)
}

// readRulesets returns the rulesets of a scope that the user can edit, with
// their rules.
func (g CISGenerator) readRulesets(s *cisScope) ([]cisRuleset, error) {
	var response *core.DetailedResponse
	listed, err := cursorPages(func(cursor *string) (page[cisRuleset], error) {
		var list struct {
			Result     *[]cisRuleset `json:"result"`
			ResultInfo struct {
				Count   *int64 `json:"count"`
				Total   *int64 `json:"total_count"`
				Cursors struct {
					After string `json:"after"`
				} `json:"cursors"`
			} `json:"result_info"`
		}
		token := ""
		if cursor != nil {
			token = *cursor
		}
		current, err := s.get("", token, &list)
		if cursor == nil { // A later refusal is not a missing feature.
			response = current
		}
		if err != nil || list.Result == nil {
			return page[cisRuleset]{}, pageError(err)
		}
		if count := list.ResultInfo.Count; count != nil && *count != int64(len(*list.Result)) {
			return page[cisRuleset]{}, fmt.Errorf("unexpected CIS page count")
		}
		return page[cisRuleset]{items: *list.Result, next: list.ResultInfo.Cursors.After, total: list.ResultInfo.Total}, nil
	}, func(ruleset *cisRuleset) *string { return &ruleset.ID })
	if err != nil {
		return nil, g.skipRefused(response, err, false, cisRulesetTypes...)
	}

	var rulesets []cisRuleset
	for _, ruleset := range listed {
		// A domain cannot edit the entry points of its instance.
		if s.seen[ruleset.ID] || s.zone != "" && ruleset.Kind == "root" {
			continue
		}
		s.seen[ruleset.ID] = true
		if ruleset.Kind == "managed" {
			g.CountSkipped(importreport.ReasonProviderManaged, "ibm_cis_ruleset", s.id(ruleset.ID))
			continue
		}
		var detail struct {
			Result *cisRuleset `json:"result"`
		}
		response, err := s.get("/"+ruleset.ID, "", &detail)
		if response != nil && response.StatusCode == http.StatusNotFound {
			g.CountSkipped(importreport.ReasonDeleted, "ibm_cis_ruleset", s.id(ruleset.ID))
			continue
		}
		if err != nil {
			if err := g.skipRefused(response, err, false, cisRulesetTypes...); err != nil {
				return nil, err
			}
			continue
		}
		if detail.Result == nil || detail.Result.ID != ruleset.ID {
			return nil, fmt.Errorf("read CIS ruleset %s: unexpected response", ruleset.ID)
		}
		if err := detail.Result.decode(); err != nil {
			return nil, err
		}
		rulesets = append(rulesets, *detail.Result)
	}
	return rulesets, nil
}

func (r *cisRuleset) decode() error {
	for _, raw := range r.Rules {
		var rule cisRule
		strict := json.NewDecoder(bytes.NewReader(raw))
		strict.DisallowUnknownFields()
		if err := strict.Decode(&rule); err != nil {
			// The rule needs an ID and a type that fits, also if it has more fields.
			rule = cisRule{}
			if err := json.Unmarshal(raw, &struct {
				ID         *string `json:"id"`
				Expression *string `json:"expression"`
			}{&rule.ID, &rule.Expression}); err != nil {
				return fmt.Errorf("read a rule of CIS ruleset %s: %w", r.ID, err)
			}
			rule.unknown = true
		}
		if rule.ID == "" {
			return fmt.Errorf("CIS ruleset %s has a rule without an ID", r.ID)
		}
		rule.supported = rule.write(flatBlock{map[string]string{}, ""}, false)
		r.rules = append(r.rules, rule)
	}
	return nil
}

func (s *cisScope) id(id string) string { return id + ":" + s.zone + ":" + s.crn }

// addRulesets writes each ruleset in one form. A covered rule belongs to
// another resource in the output.
func (g *CISGenerator) addRulesets(s *cisScope, rulesets []cisRuleset, covered func(*cisRuleset, *cisRule) bool) error {
	for i := range rulesets {
		ruleset := &rulesets[i]
		if len(ruleset.rules) == 0 {
			// CIS creates empty entry points. They have no settings.
			g.CountSkipped(importreport.ReasonProviderManaged, "ibm_cis_ruleset", s.id(ruleset.ID))
			continue
		}
		attributes := map[string]string{"cis_id": s.crn}
		if s.zone != "" {
			attributes["domain_id"] = s.zone
		}
		block := flatBlock{attributes, "rulesets.0."}
		attributes["rulesets.#"] = "1"
		block.text("description", ruleset.Description)
		block.count("rules", len(ruleset.rules))
		whole := true
		for j := range ruleset.rules {
			rule := &ruleset.rules[j]
			whole = whole && !covered(ruleset, rule) && rule.write(block.at("rules", j), true)
		}
		switch {
		case !whole:
			if err := g.addRules(s, ruleset, covered); err != nil {
				return err
			}
		case ruleset.Kind == "zone" || ruleset.Kind == "root":
			attributes["phase"] = ruleset.Phase
			g.addRuleset("ibm_cis_ruleset_entrypoint_version", s.id(ruleset.Phase), ruleset.Phase+"_"+s.name, attributes, s.dependsOn)
		default:
			attributes["ruleset_id"] = ruleset.ID
			g.addRuleset("ibm_cis_ruleset", s.id(ruleset.ID), "ruleset_"+ruleset.ID, attributes, s.dependsOn)
		}
	}
	return nil
}

func (g *CISGenerator) addRules(s *cisScope, ruleset *cisRuleset, covered func(*cisRuleset, *cisRule) bool) error {
	const kind = "ibm_cis_ruleset_rule"
	for i := range ruleset.rules {
		rule := &ruleset.rules[i]
		id := rule.ID + ":" + s.id(ruleset.ID)
		if covered(ruleset, rule) {
			g.CountSkipped(importreport.ReasonDuplicate, kind, id)
			continue
		}
		attributes := map[string]string{"cis_id": s.crn, "ruleset_id": ruleset.ID, "rule.#": "1"}
		if s.zone != "" {
			attributes["domain_id"] = s.zone
		}
		if !rule.write(flatBlock{attributes, "rule.0."}, false) {
			if err := g.SkipResource(importreport.ReasonUnsupported, kind, id, "it has settings that the IBM provider would lose in an update"); err != nil {
				return err
			}
			continue
		}
		g.addRuleset(kind, id, "rule_"+rule.ID, attributes, s.dependsOn)
	}
	return nil
}

func (g *CISGenerator) addRuleset(kind, id, name string, attributes map[string]string, dependsOn []string) {
	// A refresh keeps the rules of the state and ignores those of CIS. Without
	// the seeded ones, the configuration would not show them, and the next
	// update would fail.
	g.Resources = append(g.Resources, terraformutils.NewResource(id, normalizeResourceName(name, false), kind, "ibm",
		attributes, []string{}, map[string]interface{}{"depends_on": slices.Clone(dependsOn)}))
}

// PostConvertHook warns once if the output has rules. A plan without changes
// proves little about them, because the provider keeps the rules of the state.
func (g *CISGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "ibm_cis_global_load_balancer" {
			continue
		}
		// The provider accepts only one of both, also if proxied is false. Without
		// the TTL it would set 60 seconds.
		if r.InstanceState.Attributes["proxied"] == "true" {
			delete(r.Item, "ttl")
		} else {
			delete(r.Item, "proxied")
		}
	}
	if slices.ContainsFunc(g.Resources, func(r terraformutils.Resource) bool {
		return slices.Contains(cisRulesetTypes, strings.TrimPrefix(r.InstanceInfo.Type, "ibm_"))
	}) {
		log.Print("[WARN] ibm_cis: the IBM provider does not compare CIS rules with your configuration. " +
			"A plan can show no changes after someone changed rules in the console, and applying an edit can undo those changes. " +
			"Import again directly before you edit rules. See docs/ibmcloud.md#cis-rules-and-console-changes")
	}
	return nil
}

// write stores the rule in the form of the provider. It returns false if an
// update by the provider would change more than the user asked for.
func (r *cisRule) write(block flatBlock, nested bool) bool {
	if r.unknown || r.Action == "" || r.Logging != nil && r.Logging.Enabled != nil && !*r.Logging.Enabled {
		return false
	}
	block.text("id", r.ID)
	block.text("action", r.Action)
	block.text("description", r.Description)
	block.text("expression", r.Expression)
	block.text("ref", r.Ref)
	block.set("enabled", strconv.FormatBool(r.Enabled == nil || *r.Enabled))
	if limit := r.RateLimit; limit != nil {
		if nested || limit.RequestsToOrigin {
			return false
		}
		block.one("rate_limit", func(rate flatBlock) bool {
			rate.list("characteristics", limit.Characteristics)
			rate.text("counting_expression", limit.CountingExpression)
			rate.number("mitigation_timeout", limit.MitigationTimeout)
			rate.number("period", limit.Period)
			rate.number("requests_per_period", limit.RequestsPerPeriod)
			return true
		})
	}
	if r.ActionParameters == nil {
		return true
	}
	return block.one("action_parameters", func(parameters flatBlock) bool { return r.ActionParameters.write(parameters, nested) })
}

func (p *cisActionParameters) write(block flatBlock, nested bool) bool {
	block.text("id", p.ID)
	block.text("ruleset", p.Ruleset)
	block.list("rulesets", p.Rulesets)
	block.list("phases", p.Phases)
	block.list("products", p.Products)
	if !nested {
		block.text("version", p.Version)
		block.count("rules_to_skip", len(p.Rules))
		for i, ruleset := range slices.Sorted(maps.Keys(p.Rules)) {
			skipped := block.at("rules_to_skip", i)
			skipped.text("ruleset_id", ruleset)
			skipped.list("rule_ids", p.Rules[ruleset])
		}
	} else if len(p.Rules) != 0 || p.Version != "" && p.Version != "latest" {
		return false
	}
	if p.Response != nil {
		block.one("response", func(response flatBlock) bool {
			response.text("content", p.Response.Content)
			response.text("content_type", p.Response.ContentType)
			response.number("status_code", p.Response.StatusCode)
			return true
		})
	}
	if p.Overrides == nil {
		return true
	}
	return block.one("overrides", p.Overrides.write)
}

// The provider does not send sensitivity levels or a false default, and sends
// false for a rule or category that has no value.
func (o *cisOverrides) write(block flatBlock) bool {
	if o.SensitivityLevel != "" || o.Enabled != nil && !*o.Enabled ||
		slices.ContainsFunc(slices.Concat(o.Rules, o.Categories), func(o cisOverride) bool { return o.Enabled == nil || o.SensitivityLevel != "" }) {
		return false
	}
	block.text("action", o.Action)
	if o.Enabled != nil {
		block.set("enabled", "true")
	}
	block.count("override_rules", len(o.Rules))
	for i, rule := range o.Rules {
		override := block.at("override_rules", i)
		override.text("rule_id", rule.ID)
		override.text("action", rule.Action)
		override.set("enabled", strconv.FormatBool(*rule.Enabled))
		override.number("score_threshold", rule.ScoreThreshold)
	}
	block.count("categories", len(o.Categories))
	for i, category := range o.Categories {
		override := block.at("categories", i)
		override.text("category", category.Category)
		override.text("action", category.Action)
		override.set("enabled", strconv.FormatBool(*category.Enabled))
	}
	return true
}

// A flatBlock writes one nested block of a flat state. It leaves out zero
// values, which the provider reads in the same way as missing ones.
type flatBlock struct {
	attributes map[string]string
	prefix     string
}

func (b flatBlock) at(name string, index int) flatBlock {
	return flatBlock{b.attributes, b.prefix + name + "." + strconv.Itoa(index) + "."}
}

// one writes a single nested block. The configuration cannot show an empty one,
// so the state must not have it either.
func (b flatBlock) one(name string, write func(flatBlock) bool) bool {
	before := len(b.attributes)
	ok := write(b.at(name, 0))
	if len(b.attributes) != before {
		b.count(name, 1)
	}
	return ok
}

func (b flatBlock) set(name, value string) { b.attributes[b.prefix+name] = value }

func (b flatBlock) text(name, value string) {
	if value != "" {
		b.set(name, value)
	}
}

func (b flatBlock) number(name string, value int64) {
	if value != 0 {
		b.set(name, strconv.FormatInt(value, 10))
	}
}

func (b flatBlock) count(name string, n int) {
	if n != 0 {
		b.set(name+".#", strconv.Itoa(n))
	}
}

func (b flatBlock) list(name string, values []string) {
	b.count(name, len(values))
	for i, value := range values {
		b.set(name+"."+strconv.Itoa(i), value)
	}
}

// migratedCISWAF reports that a domain uses managed rules. CIS then no longer
// offers WAF packages for it.
func migratedCISWAF(rulesets []cisRuleset) bool {
	return slices.ContainsFunc(rulesets, func(ruleset cisRuleset) bool {
		return ruleset.Phase == cisManagedRules && slices.ContainsFunc(ruleset.rules, func(rule cisRule) bool { return rule.unknown || rule.Action == "execute" })
	})
}

// selects reports whether a filter names one of the types.
func (g CISGenerator) selects(types ...string) bool {
	return slices.ContainsFunc(g.Filter, func(f terraformutils.ResourceFilter) bool { return slices.Contains(types, f.ServiceName) })
}

// selectsID reports whether an ID filter for the type names the object.
func (g CISGenerator) selectsID(kind string, resource terraformutils.Resource) bool {
	return slices.ContainsFunc(g.Filter, func(f terraformutils.ResourceFilter) bool {
		return f.FieldPath == "id" && f.AcceptableValues != nil && f.IsApplicable(kind) && slices.Contains(f.AcceptableValues, resource.InstanceState.ID)
	})
}

// skipRefused leaves out types that CIS refuses to list, and reports them. IBM
// replaces the WAF and filter APIs by rulesets and does not document how the old
// ones answer afterwards, so it accepts every refusal of the request. Trouble
// with the session or the service still stops the import, and so does a refusal
// of a type that a filter names. The first type names the list.
func (g CISGenerator) skipRefused(response *core.DetailedResponse, err error, replaced bool, types ...string) error {
	if err == nil {
		return nil
	}
	status := 0
	if response != nil {
		status = response.StatusCode
	}
	switch {
	case status < 400 || status > 499 || g.selects(types...),
		slices.Contains([]int{http.StatusUnauthorized, http.StatusRequestTimeout, http.StatusTooManyRequests}, status):
		return fmt.Errorf("list ibm_%s: %w", types[0], err)
	}
	reason := importreport.ReasonIncompleteDiscovery
	switch {
	case replaced, status == http.StatusNotFound, status == http.StatusGone:
		reason = importreport.ReasonUnavailable
	case status == http.StatusForbidden:
		reason = importreport.ReasonPermission
	}
	log.Printf("Skipping ibm_%s: CIS refused to list it (%s)", types[0], reason)
	g.CountUnread(reason, "ibm_"+types[0])
	return nil
}
