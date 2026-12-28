// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/provideraddr"
	"github.com/chenrui333/terraformer/internal/retired"
)

// A mapRule says what a provider does with a map argument that old state has.
// Add one only with a test of the pinned provider.
type mapRule struct{ guide string }

// watched returns the rule of an argument, or nil.
//
// heroku_app.config_vars is optional and computed. Without it in the
// configuration, provider 5.4.2 keeps what state has. With a part of it, the
// provider removes the rest from the app. The functional case of Heroku plans
// both.
func watched(typ, argument string) *mapRule {
	if typ == "heroku_app" && argument == "config_vars" {
		return &mapRule{"docs/heroku.md"}
	}
	return nil
}

var watchedMaps = map[string][]string{"heroku_app": {"config_vars"}}

// The provider reads the primary interface of an instance into its own block and
// into these arguments, and rejects a configuration with both.
var instanceInterface = []string{
	"associate_public_ip_address", "enable_primary_ipv6", "ipv6_address_count", "ipv6_addresses", "private_ip",
	"secondary_private_ips", "security_groups", "source_dest_check", "subnet_id", "vpc_security_group_ids",
}

// Current imports leave these out. Their values change outside of Terraform:
// by a failover, a finished step, or a volume or group that another resource
// manages. The old configuration can then replace or move the object.
var changesOutside = map[string][]string{
	"aws_db_instance":              {"availability_zone"},
	"aws_dms_replication_instance": {"availability_zone"},
	"aws_emr_cluster":              {"step"},
	"aws_instance":                 {"associate_public_ip_address", "ebs_block_device", "host_id"},
	"aws_redshift_cluster":         {"availability_zone"},
}

// leftOut tells why a current import leaves out an argument that the old
// configuration still has. Add one only with a functional case that imports it.
func leftOut(typ, argument string, old []string) string {
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(old, name) })
	}
	const block = "primary_network_interface"
	other := map[string]string{"ipv6_address_count": "ipv6_addresses", "ipv6_addresses": "ipv6_address_count",
		"placement_group": "placement_group_id", "placement_group_id": "placement_group"}[argument]
	switch {
	case typ == "aws_instance" && (other != "" && has(other) || argument == block && has(instanceInterface...) ||
		has(block) && slices.Contains(instanceInterface, argument)):
		return "rejected"
	case typ == "aws_instance" && argument == "security_groups" && has("vpc_security_group_ids"), slices.Contains(changesOutside[typ], argument):
		return "changes-outside"
	}
	return ""
}

// providerSettings lists the types for which an update of only timeouts or these
// arguments changes nothing live. No AWS object has them. Old state has no
// value for them, and the provider then plans to write false to state. Add one
// only with a case in tests/providers/upgrade.py that applies the change and
// sees no request except reads.
var providerSettings = map[string][]string{
	"aws_docdb_cluster":    {"skip_final_snapshot"},
	"aws_instance":         {"force_destroy", "user_data_replace_on_change"},
	"aws_neptune_cluster":  {"skip_final_snapshot"},
	"aws_redshift_cluster": {"apply_immediately", "skip_final_snapshot"},
}

// The effect of a finding if someone applies the new configuration to the old
// state. A plan shows the real one.
const (
	Destroy = "destroy" // the object is deleted
	Replace = "replace" // deleted and created again, or another object changed
	Update  = "update"  // changed in place
	Create  = "create"
	Unknown = "unknown" // only the provider or a plan can tell
	None    = "none"    // the remote object stays as it is
)

var effectOrder = []string{Destroy, Replace, Update, Create, Unknown, None}

type meaning struct{ text, action string }

// explain returns what a finding means and what to do. The advice for one rule
// of a code can be wrong for another.
func explain(g *group) meaning {
	if m, ok := ruled[[2]string{g.code, g.rule}]; ok && (g.code != "argument-removed" || g.detail == "") {
		return m
	}
	m := codes[g.code]
	if g.code == "argument-removed" && g.detail != "" {
		m.action = "Leave it out, or read " + g.detail + " first. If you add only some entries, the provider removes the others."
	}
	return m
}

const leaveOut = "Leave it out. If you keep the old configuration, remove the argument there too."

// ruled replaces the text of codes for one rule.
var ruled = map[[2]string]meaning{
	{"argument-removed", "rejected"}:        {"The provider does not accept the argument next to another one of the old configuration.", leaveOut},
	{"argument-removed", "changes-outside"}: {"Imports leave the argument out, because its value can change outside of Terraform. The old configuration can then replace or move the object.", leaveOut},
	{"argument-removed", "credential"}:      {"Imports leave the argument out, because it can hold a credential.", "Check a plan. If Terraform must set it, use a variable from a secret store."},
	{"duplicate-owner", "keep"}:             {"Several resources manage the same object. This one has the right type.", "Keep this one. Run terraform state rm for the copies with the rule wrong-service, then remove their configuration."},
	{"duplicate-owner", "wrong-service"}:    {"Several resources manage the same object. This one belongs to another service.", "Do not keep this one. Run terraform state rm for its address, then remove its configuration. Never destroy it: it is the real object."},
	{"planned-destroy", "still-imported"}:   {"Terraform plans to delete an object that the new output still has, so it is in use.", "Stop. If only its address changed, add a moved block. If it belongs to another folder or type, import it there and run terraform state rm for the old address."},
	{"planned-update", "timeouts-only"}:     {"Terraform plans to change only the timeouts, which it keeps in state.", "Usually nothing live changes, but the provider can still send an update."},
	{"planned-update", "state-only"}:        {"Terraform plans to change only settings that it keeps in state, such as timeouts.", "Nothing to do. The live object does not change."},
}

const leaveState = "Do not apply the new configuration to the old state. Run terraform state rm for the address, or keep its old configuration."

// Finding codes. docs/upgrade-review.md explains each.
var codes = map[string]meaning{
	"new-object":          {"Only the new output has the object. With the old state, Terraform would try to create it.", "Add an import block with its ID, run terraform import, or leave its configuration out."},
	"possible-move":       {"A resource with the same type and ID has another address or folder. IDs of this form can repeat under another parent, region or account.", "Compare both resources first. Only if they are the same object, add a moved block or run terraform state mv."},
	"removed-block":       {"A removed block names the resource and does not say destroy = false. Terraform deletes the object by default, OpenTofu keeps it.", "Add a lifecycle block with destroy = false to keep the object."},
	"new-address":         {"The old configuration does not have this address. Without the old state, nobody can tell if the object is new or had another address.", "Supply the old state, then review again."},
	"already-gone":        {"The live object no longer exists. The refresh of the plan found that.", "Nothing is left to delete. Check that this was intended."},
	"planned-destroy":     {"Terraform plans to delete the object.", "Stop unless you want to delete it. To keep it, run terraform state rm for the address or restore its configuration."},
	"planned-replace":     {"Terraform plans to delete the object and create it again.", "Stop and find the argument that forces it. A changed address needs a moved block or terraform state mv."},
	"planned-update":      {"Terraform plans to change the object.", "Compare the change with the live object before you apply."},
	"planned-argument":    {"Terraform plans to clear an argument that state has.", "Add the argument to the configuration if you want to keep it."},
	"planned-entries":     {"Terraform plans to remove entries from a map and keeps others.", "List every entry that you want to keep."},
	"planned-create":      {"Terraform plans to create an object.", "If the object exists already, import it or move its old address instead."},
	"planned-forget":      {"Terraform plans to stop managing the object without deleting it.", "Check that something else manages it."},
	"planned-move":        {"Terraform plans to move the state to another address.", "Check that both addresses mean the same object."},
	"omitted":             {"The old state manages an object that the new output does not have.", leaveState},
	"address-missing":     {"The new configuration does not have this address. Without the new state, nobody can tell if the object has another address.", "Supply the new state, then review again."},
	"removed-integration": {"Terraformer no longer imports this resource type.", leaveState},
	"changed-address":     {"The object has another address in the new output.", "Add a moved block or run terraform state mv before you use the new configuration with the old state."},
	"changed-type":        {"The object has another resource type in the new output.", "Terraform cannot move it between these types without provider support. Import it at the new address, then run terraform state rm for the old one."},
	"changed-folder":      {"The new output has another division into folders, so the object belongs to another state.", "Move the resource between the two states, or start with the new state."},
	"address-collision":   {"The new output has another ID at this address. It is a different object, or the provider changed the form of the ID.", "Do not apply it to the old state before you know which. Move the old address away first."},
	"duplicate-owner":     {"Several resources manage the same object. Deleting one of them deletes it for all.", "Keep one. Run terraform state rm for each of the others, then remove their configuration."},
	"repeated-identity":   {"Several resources have the same type and ID. They can be the same object.", "Compare them. If they are the same object, keep one and run terraform state rm for the others."},
	"wrong-service":       {"The object belongs to another service, which has its own resource type.", "Run terraform state rm for the address, then remove its configuration. Never destroy it: it is the real object."},
	"argument-removed":    {"The old configuration set an argument that the new one does not have.", "Check a plan. Add the argument if you want Terraform to keep managing it."},
	"argument-added":      {"The new configuration sets an argument that the old one did not. The new provider version can require it.", "Compare its value with the live object in a plan."},
	"entries-removed":     {"Old state has map entries that the new configuration does not list. The provider removes them from the live object.", "List every entry, or remove the resource from state and import it again."},
	"tainted":             {"The old state marks the object as tainted. Terraform replaces it with the next apply.", "Run terraform untaint if the object is healthy."},
	"deposed":             {"The old state has a leftover of an unfinished replacement. Terraform deletes it with the next apply.", "Check the leftover object before you apply anything."},
}

// Gap codes: evidence that is missing. Finding nothing proves nothing then.
var gapCodes = map[string]meaning{
	"not-supplied":             {"Nothing was supplied for this side.", "Supply an output folder or a state file."},
	"empty-folder":             {"The folder has no configuration and no state.", "Check the path."},
	"unreadable-folder":        {"A folder cannot be read.", "Fix its permissions."},
	"linked-file":              {"A link to a file was not followed.", "Copy the file."},
	"interrupted-publication":  {"An import stopped while it wrote this output.", "Run terraformer recover first."},
	"ignored-state":            {"A folder has a state file with another name, which was not read.", "Name it with --old-state or --new-state, or move it away."},
	"address-only":             {"Objects could be compared only by their address, not by their ID.", "Supply the state of both sides."},
	"unreadable-state":         {"State is damaged, encrypted, cut off or not version 4.", "Use the output of terraform state pull. Upgrade older formats with a copy and the Terraform version that wrote them."},
	"state-missing":            {"Configuration has no state, so its objects cannot be identified.", "Supply the state, for example from terraform state pull if a bucket has it."},
	"configuration-missing":    {"State has objects without configuration, so their arguments cannot be compared.", "Supply the folder with the configuration."},
	"unreadable-configuration": {"A configuration file is damaged, cut off or uses a form that this command does not read.", "Run terraform validate in the folder."},
	"undecided-configuration":  {"Variables, functions, conditions, dynamic blocks, count or for_each decide if an argument or a resource exists.", "Check these resources in a plan."},
	"modules-not-read":         {"The configuration calls modules, which this command does not read.", "Check a plan."},
	"repeated-address":         {"Two blocks of one folder have the same address. Terraform refuses them.", "Rename one of them."},
	"ambiguous-address":        {"Several folders have the address of an object in a separate state file.", "Supply each folder with its own state."},
	"unreadable-manifest":      {"An output manifest is damaged.", "Import again into an empty folder."},
	"missing-file":             {"The output manifest lists a file that does not exist.", "Restore the file or import again."},
	"no-identity":              {"State has objects without an ID.", "Refresh the state."},
	"ambiguous-identity":       {"Several objects have the same ID, and nothing shows which is which.", "Compare them by hand."},
	"unreadable-outcome":       {"An import outcome is damaged or of another version.", "Use the file that import --report-format outcome wrote."},
	"incomplete-import":        {"The new import left something out or was not published.", "Read its outcome file and fix what you can. For skips that you expect, import again with --strict and --strict-accept."},
	"unreadable-plan":          {"The file is not a plan as JSON. Without the name of a plan file, terraform show -json writes the state.", "Use the output of terraform show -json PLANFILE."},
	"incomplete-plan":          {"Terraform could not finish the plan or deferred a part of it.", "Fix the cause and plan again."},
	"unknown-plan-action":      {"The plan has an action that this version does not know.", "Read the plan itself."},
	"not-planned":              {"No plan has the resources of a new folder.", "Make one plan for each new folder and supply all of them."},
	"plan-other-state":         {"No plan started from this old state, or a plan has other resources in its state.", "Plan the new configuration with a copy of the old state, not with the new state."},
	"plan-misses-object":       {"The refresh of a plan did not find an object that the new output still has.", "Check the account, region and credentials of the plan. If someone deleted the object since, import again."},
	"plan-mismatch":            {"A plan does not have exactly the resources of one new folder.", "Make one complete plan for each new folder, without -target."},
}

// Limits are true for every review.
var limits = []Limit{
	{"values-not-compared", "Changed values, also of provider blocks, are not compared. Only a plan shows them."},
	{"static-files", "Inferred findings come from files alone. No provider and no service was asked."},
	{"requested-only", "The files show only what each import was asked to read."},
	{"equal-ids", "Equal IDs in different folders count as one object only if the ARN agrees."},
}

var (
	typeName     = lazyregexp.New(`^[a-z][a-z0-9]*(_[a-z0-9]+)+$`)
	argumentName = lazyregexp.New(`^[a-z][a-z0-9_]{0,63}$`)
	version      = lazyregexp.New(`^(dev|((~>|>=|<=|!=|=|>|<) ?)?v?[0-9]{1,5}(\.[0-9]{1,5}){0,2}(-(alpha|beta|rc|pre|dev)\.?[0-9]{0,4})?(, ?((~>|>=|<=|!=|=|>|<) ?)?[0-9]{1,5}(\.[0-9]{1,5}){0,2})*)$`)
)

// publicType leaves out types of providers that Terraformer does not know: they
// can name something private.
func publicType(typ string) string {
	if provideraddr.Known(typ) && len(typ) <= 128 && typeName.MatchString(typ) {
		return typ
	}
	return ""
}

func publicArgument(name string) string {
	if argumentName.MatchString(name) {
		return name
	}
	return ""
}

func publicVersion(text string) string {
	if len(text) <= 64 && version.MatchString(text) {
		return text
	}
	return ""
}

// retirement explains why Terraformer dropped a type, without the advice for
// saved plans after the semicolon.
func retirement(typ string) string {
	if publicType(typ) == "" {
		return ""
	}
	err := retired.Resource(typ)
	if err == nil {
		return ""
	}
	text, _, _ := strings.Cut(err.Error(), ";")
	return text
}

// clearedArgument reports that imports leave out an argument, because it holds
// a credential.
func clearedArgument(typ, argument string) bool {
	rule := credentials.For(typ)
	return rule != nil && slices.ContainsFunc(rule.Cleared(), func(path string) bool {
		first, _, _ := strings.Cut(path, ".")
		return first == argument
	})
}

// Reasons that an import outcome can give. Other text in the file is not printed.
var outcomeReasons = []string{
	"authentication", "cancelled", "conversion", "credential", "deleted", "duplicate", "incomplete-discovery", "internal", "not-found",
	"not-ready", "operator-input", "ownership", "permission", "provider-error", "provider-managed", "publication", "rate-limit", "unavailable",
	"unexplained", "unsupported",
}

// publicProvider shortens a provider source to a name that Terraformer knows.
func publicProvider(source string) string {
	name := source[strings.LastIndexByte(source, '/')+1:]
	if provideraddr.Known(name + "_") {
		return name
	}
	return ""
}
