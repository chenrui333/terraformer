// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var (
	leftIDs  = []string{leftVPC, "vpc-11111112"}
	rightIDs = []string{rightVPC, "vpc-22222223"}
	ghosts   = []string{"vpc-99999991", "vpc-99999992"}
)

// world is an aligned move of two networks. Each injection breaks one thing.
type world struct {
	t                     *testing.T
	day                   string
	left, right           object
	leftStates            []object
	rightStates           []object
	pairs                 []string
	leftContext           []object
	rules                 []object
	noDestinationEvidence bool
	queues                bool // both sides scan a mapped queue as well
	crossBound            bool // the destination state also manages the source account
	noLineage             bool // no state can be told apart from a copy
}

const awsProvider = `provider["registry.terraform.io/hashicorp/aws"]`

func newWorld(t *testing.T, day string) *world {
	return &world{t: t, day: day,
		left: snapshot(leftAccount, day, leftIDs...), right: snapshot(rightAccount, day, rightIDs...),
		leftStates: []object{state("left", leftIDs...)}, rightStates: []object{state("right", rightIDs...)},
		pairs: []string{leftIDs[0], rightIDs[0], leftIDs[1], rightIDs[1]}}
}

func (w *world) manifest(previous string) string {
	e := evidence{w.t, w.t.TempDir()}
	if w.noLineage {
		for _, s := range append(slices.Clone(w.leftStates), w.rightStates...) {
			delete(s, "lineage")
		}
	}
	side := func(name, account string, s object, states []object) object {
		m := object{"inventory": filepath.Base(e.write("canary-"+name+".json", s))}
		var files, bindings []string
		for i, st := range states {
			files = append(files, filepath.Base(e.write(fmt.Sprintf("canary-%s-%d.tfstate", name, i), st)))
			bindings = append(bindings, fmt.Sprintf("%d:aws:%s:us-east-1", i+1, account))
		}
		if len(files) > 0 {
			m["states"], m["bindings"] = files, bindings
		}
		return m
	}
	mapping := pairs(w.pairs...)
	if w.queues {
		mapping["pairs"] = append(mapping["pairs"].([]object), object{"logical_id": "canary-queue", "type": "aws_sqs_queue",
			"left": queue(leftAccount), "right": queue(rightAccount)})
	}
	m := object{"version": 1, "source": side("left", leftAccount, w.left, w.leftStates),
		"mapping": filepath.Base(e.write("canary-pairs.json", mapping))}
	if w.noDestinationEvidence {
		w.rightStates = nil
	}
	m["destination"] = side("right", rightAccount, w.right, w.rightStates)
	if w.crossBound {
		scope := func(provider, account string) object {
			return object{"provider": provider, "account": account, "region": "us-east-1"}
		}
		delete(m["destination"].(object), "bindings")
		m["destination"].(object)["workspaces"] = filepath.Base(e.write("canary-workspaces.json", object{"version": 1, "workspaces": []object{{
			"state": 1, "workspace": "canary", "lineage": w.rightStates[0]["lineage"],
			"providers": []object{scope(awsProvider, rightAccount), scope(awsProvider+".source", leftAccount)}}}}))
	}
	var context []string
	for i, s := range w.leftContext {
		context = append(context, filepath.Base(e.write(fmt.Sprintf("canary-context-%d.json", i), s)))
	}
	if len(context) > 0 {
		m["source"].(object)["context"] = context
	}
	if len(w.rules) > 0 {
		m["policy"] = filepath.Base(e.write("canary-policy.json", object{"version": 1, "declarations": w.rules}))
	}
	if previous != "" {
		m["previous"] = previous
	}
	return e.write("canary-manifest.json", m)
}

func (w *world) private() string {
	path := filepath.Join(w.t.TempDir(), "canary-previous.json")
	run(w.t, 0, "assess", "--as-of", asOf, "--manifest", w.manifest(""), "--private-report", path)
	return path
}

func (w *world) region(region string, ids ...string) object {
	s := snapshot(leftAccount, w.day, ids...)
	s["region"] = region
	s["provenance"].(object)["endpoint_region"] = region
	return s
}

func (w *world) resource(kind, name, id string) object {
	return object{"mode": "managed", "type": kind, "name": name, "provider": `provider["registry.terraform.io/hashicorp/aws"]`,
		"instances": []object{{"attributes": object{"id": id}}}}
}

// at and without select the instances that an injection affects.
func at(all []string, ids []int) []string {
	var list []string
	for _, i := range ids {
		list = append(list, all[i])
	}
	return list
}

func without(all []string, ids []int) []string {
	list := slices.Clone(all)
	for _, id := range at(all, ids) {
		list = slices.DeleteFunc(list, func(s string) bool { return s == id })
	}
	return list
}

func add(s object, resources ...object) {
	s["resources"] = append(s["resources"].([]object), resources...)
}

func taint(s object, i int) {
	s["resources"].([]object)[i]["instances"].([]object)[0]["status"] = "tainted"
}

func link(ids ...string) []object {
	links := []object{}
	for _, id := range ids {
		links = append(links, object{"type": "aws_vpc", "id": id, "relation": "peer"})
	}
	return links
}

// scanQueues adds one mapped queue that only the destination manages.
func (w *world) scanQueues() {
	for _, side := range []struct {
		s       object
		account string
	}{{w.left, leftAccount}, {w.right, rightAccount}} {
		side.s["collections"] = append(side.s["collections"].([]object), object{"type": "aws_sqs_queue", "status": "complete", "permission": "sqs:ListQueues",
			"resources": []object{{"id": queue(side.account), "ownership": "account", "evidence": []string{"caller-account"},
				"config": object{"fifo_queue": "false", "max_receive_count": "(not set)", "visibility_timeout_seconds": "30",
					"message_retention_seconds": "345600", "delay_seconds": "0", "max_message_size": "262144",
					"receive_wait_time_seconds": "0", "encryption": "SSE-SQS", "content_based_deduplication": "(not set)"}}}})
		p := side.s["provenance"].(object)
		p["selected_types"] = []string{"aws_vpc", "aws_sqs_queue"}
		p["read_permissions"].(object)["aws_sqs_queue"] = "sqs:ListQueues"
	}
	w.queues = true
	w.claimQueue(w.rightStates[0], rightAccount, "canary", "sqs.us-east-1.amazonaws.com", "canary")
}

const endpoint = "vpce-0123456789abcdef0-canary.sqs.us-east-1.vpce.amazonaws.com"

func queue(account string) string { return "arn:aws:sqs:us-east-1:" + account + ":canary" }

func (w *world) claimQueue(s object, account, address, host, name string) {
	url := "https://" + host + "/" + account + "/" + name
	r := w.resource("aws_sqs_queue", address, url)
	r["instances"].([]object)[0]["attributes"].(object)["url"] = url
	add(s, r)
}

// scanPermissions adds a complete scan that returned no endpoint permission.
func (w *world) scanPermissions() {
	const kind, permission = "aws_vpc_endpoint_service_allowed_principal", "ec2:DescribeVpcEndpointServiceConfigurations"
	for _, s := range []object{w.left, w.right} {
		s["collections"] = append(s["collections"].([]object), object{"type": kind, "status": "complete", "permission": permission, "resources": []object{}})
		p := s["provenance"].(object)
		p["selected_types"] = []string{"aws_vpc", kind}
		p["read_permissions"].(object)[kind] = permission
	}
}

func (w *world) claimPermission(s object, provider string, i int) {
	r := w.resource("aws_vpc_endpoint_service_allowed_principal", fmt.Sprint("canary", i), "vpce-svc-perm-0123456789abcdef0")
	attributes := r["instances"].([]object)[0]["attributes"].(object)
	attributes["vpc_endpoint_service_id"], attributes["principal_arn"] = fmt.Sprint("vpce-svc-0123456789abcdef", i), "*"
	r["provider"] = provider
	add(s, r)
}

type injection struct {
	name   string
	gates  string // applicable besides the two comparison gates
	max    int    // instances that share a reason code
	inject func(w *world, ids ...int)
	// The evidence is too weak to compare blockers even when nothing changed.
	blind bool
	fixed bool // only one identity to inject
}

func rule(key, class, partition, expires string) object {
	d := decision("aws/" + leftAccount + "/us-east-1/aws_vpc/" + key)
	d["classification"], d["partition"], d["expires"] = class, partition, expires
	return d
}

var injections = []injection{
	{"drift", "blockers,drift", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			resources(w.right)[i]["config"].(object)["cidr"] = "10.99.7.0/24"
		}
	}, false, false},
	{"drift in another field", "blockers,drift", 2, func(w *world, ids ...int) {
		config := resources(w.right)[0]["config"].(object)
		if slices.Contains(ids, 0) {
			config["cidr"] = "10.99.7.0/24"
		}
		if slices.Contains(ids, 1) {
			config["tenancy"] = "dedicated"
		}
	}, false, false},
	{"dependency drift", "blockers,drift", 2, func(w *world, ids ...int) {
		links := []object{}
		for _, i := range ids {
			links = append(links, object{"type": "aws_vpc", "id": leftIDs[1], "relation": []string{"peer", "transit"}[i]})
		}
		resources(w.left)[0]["links"] = links
	}, false, false},
	{"duplicate owner", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.leftStates = append(w.leftStates, state("second", at(leftIDs, ids)...))
	}, false, false},
	{"another owner", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			w.leftStates = append(w.leftStates, state(fmt.Sprint("extra", i), leftIDs[0]))
		}
	}, false, false},
	{"no owner", "blockers", 2, func(w *world, ids ...int) {
		w.rightStates = []object{state("right", without(rightIDs, ids)...)}
	}, false, false},
	{"taint", "blockers", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			taint(w.leftStates[0], i)
		}
	}, false, false},
	{"taint of another owner", "blockers", 2, func(w *world, ids ...int) {
		w.leftStates = append(w.leftStates, state("second", leftIDs[0]))
		for _, i := range ids {
			taint(w.leftStates[i], 0)
		}
	}, false, false},
	{"state only", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.leftStates[0] = state("left", append(slices.Clone(leftIDs), at(ghosts, ids)...)...)
	}, false, false},
	{"another owner of a state-only object", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			w.leftStates = append(w.leftStates, state(fmt.Sprint("extra", i), ghosts[0]))
		}
	}, false, false},
	{"another address in one state", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			add(w.leftStates[0], w.resource("aws_vpc", fmt.Sprint("canary", i), leftIDs[0]))
		}
	}, false, false},
	{"another address of a state-only object", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			add(w.leftStates[0], w.resource("aws_vpc", fmt.Sprint("canary", i), ghosts[0]))
		}
	}, false, false},
	{"another address on the other side", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.crossBound = true
		for _, i := range ids {
			r := w.resource("aws_vpc", fmt.Sprint("canary", i), leftIDs[0])
			r["provider"] = awsProvider + ".source"
			add(w.rightStates[0], r)
		}
	}, false, false},
	{"unsupported type", "blockers", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			add(w.leftStates[0], w.resource("aws_not_in_catalog", fmt.Sprint("canary", i), "canary"))
		}
	}, false, false},
	{"unsupported instance", "blockers", 2, func(w *world, ids ...int) {
		r := w.resource("aws_not_in_catalog", "canary", "canary")
		r["instances"] = []object{}
		for _, i := range ids {
			r["instances"] = append(r["instances"].([]object), object{"index_key": fmt.Sprint("canary", i), "attributes": object{"id": "canary"}})
		}
		add(w.leftStates[0], r)
	}, false, false},
	{"unsupported object at one address", "blockers", 1, func(w *world, ids ...int) {
		add(w.leftStates[0], w.resource("aws_not_in_catalog", "canary", fmt.Sprint("canary", ids[0])))
	}, false, false},
	{"unresolved claim", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		// An interface endpoint proves neither the account nor the region, so
		// the claim could mean the unowned queue but matches nothing.
		w.scanQueues()
		for _, i := range ids {
			w.claimQueue(w.leftStates[0], leftAccount, fmt.Sprint("canary", i), endpoint, "canary")
		}
	}, false, false},
	{"unresolved claim beside an owner", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.scanQueues()
		w.claimQueue(w.leftStates[0], leftAccount, "canary", "sqs.us-east-1.amazonaws.com", "canary")
		for _, i := range ids {
			w.claimQueue(w.leftStates[0], leftAccount, fmt.Sprint("canary", i), endpoint, "canary")
		}
	}, false, false},
	{"unresolved claim that matches no row", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.scanQueues()
		w.claimQueue(w.leftStates[0], leftAccount, "canary", "sqs.us-east-1.amazonaws.com", "canary")
		for _, i := range ids {
			w.claimQueue(w.leftStates[0], leftAccount, fmt.Sprint("canary", i), endpoint, fmt.Sprint("gone", i))
		}
	}, false, false},
	{"opposite claim that matches no row", "blockers,ownership-conflicts,incomplete-evidence", 2, func(w *world, ids ...int) {
		w.scanQueues()
		w.crossBound = true
		w.claimQueue(w.leftStates[0], leftAccount, "canary", "sqs.us-east-1.amazonaws.com", "canary")
		for _, i := range ids {
			w.claimQueue(w.rightStates[0], leftAccount, fmt.Sprint("canary", i), endpoint, fmt.Sprint("gone", i))
			added := w.rightStates[0]["resources"].([]object)
			added[len(added)-1]["provider"] = awsProvider + ".source"
		}
	}, false, false},
	{"unobserved claim that a scan could miss", "blockers,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.scanPermissions()
		for _, i := range ids {
			w.claimPermission(w.leftStates[0], awsProvider, i)
		}
	}, false, false},
	{"unobserved opposite claim that a scan could miss", "blockers,ownership-conflicts,incomplete-evidence", 2, func(w *world, ids ...int) {
		w.scanPermissions()
		w.crossBound = true
		for _, i := range ids {
			w.claimPermission(w.rightStates[0], awsProvider+".source", i)
		}
	}, false, false},
	{"unresolved claim on the other side", "blockers,ownership-conflicts,incomplete-evidence", 2, func(w *world, ids ...int) {
		w.scanQueues()
		w.crossBound = true
		w.claimQueue(w.leftStates[0], leftAccount, "canary", "sqs.us-east-1.amazonaws.com", "canary")
		for _, i := range ids {
			w.claimQueue(w.rightStates[0], leftAccount, fmt.Sprint("canary", i), endpoint, "canary")
			added := w.rightStates[0]["resources"].([]object)
			added[len(added)-1]["provider"] = awsProvider + ".source"
		}
	}, false, false},
	{"another manager", "blockers", 1, func(w *world, ids ...int) {
		resources(w.left)[0]["ownership"] = "external"
		resources(w.left)[0]["evidence"] = []string{[]string{"cloudformation-stack-tag", "karpenter-tag"}[ids[0]]}
	}, false, false},
	{"unscanned type", "incomplete-evidence", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			add(w.leftStates[0], w.resource("aws_subnet", fmt.Sprint("canary", i), fmt.Sprint("subnet-1111111", i)))
		}
	}, false, false},
	{"unscanned object with two owners", "incomplete-evidence,ownership-conflicts", 2, func(w *world, ids ...int) {
		w.leftStates = append(w.leftStates, state("second"))
		for _, i := range ids {
			for _, s := range w.leftStates {
				add(s, w.resource("aws_subnet", fmt.Sprint("canary", i), fmt.Sprint("subnet-1111111", i)))
			}
		}
	}, false, false},
	{"out of scope state", "incomplete-evidence", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			add(w.leftStates[0], w.resource("aws_iam_role", fmt.Sprint("canary", i), fmt.Sprint("canary", i)))
		}
	}, false, false},
	{"denied context", "incomplete-evidence", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			s := w.region([]string{"us-west-2", "us-east-2"}[i])
			s["collections"].([]object)[0]["status"] = "denied"
			w.leftContext = append(w.leftContext, s)
		}
	}, false, false},
	{"context dependency gap", "incomplete-evidence", 2, func(w *world, ids ...int) {
		s := w.region("us-west-2", "vpc-55555551", "vpc-55555552")
		for _, i := range ids {
			resources(s)[i]["links"] = link(ghosts[i])
		}
		w.leftContext = []object{s}
	}, false, false},
	{"missing dependency", "blockers,incomplete-evidence", 2, func(w *world, ids ...int) { resources(w.left)[0]["links"] = link(at(ghosts, ids)...) }, false, false},
	{"inferred dependency", "blockers,incomplete-evidence", 1, func(w *world, _ ...int) {
		links := link(leftIDs[1])
		links[0]["inferred"] = true
		resources(w.left)[0]["links"] = links
	}, false, true},
	{"cycle", "blockers", 1, func(w *world, _ ...int) {
		for _, side := range []struct {
			s   object
			ids []string
		}{{w.left, leftIDs}, {w.right, rightIDs}} {
			resources(side.s)[0]["links"], resources(side.s)[1]["links"] = link(side.ids[1]), link(side.ids[0])
		}
	}, false, true},
	{"external", "blockers", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			resources(w.left)[i]["ownership"] = "external"
		}
	}, false, false},
	{"unknown owner", "blockers", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			resources(w.right)[i]["ownership"] = "unknown"
		}
	}, false, false},
	{"unknown field", "blockers,incomplete-evidence,drift", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			delete(resources(w.right)[i]["config"].(object), "tenancy")
		}
	}, false, false},
	{"unknown second field", "blockers,incomplete-evidence,drift", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			delete(resources(w.right)[0]["config"].(object), []string{"tenancy", "cidr"}[i])
		}
	}, false, false},
	{"unobserved field", "blockers,incomplete-evidence,drift", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			delete(resources(w.left)[i]["config"].(object), "tenancy")
			delete(resources(w.right)[i]["config"].(object), "tenancy")
		}
	}, false, false},
	{"unmapped", "blockers,drift", 1, func(w *world, ids ...int) { w.pairs = slices.Delete(w.pairs, 2*ids[0], 2*ids[0]+2) }, false, false},
	{"missing destination", "blockers,drift", 1, func(w *world, ids ...int) {
		w.right = snapshot(rightAccount, w.day, without(rightIDs, ids)...)
		w.rightStates = []object{state("right", without(rightIDs, ids)...)}
	}, false, false},
	{"identity of an absent destination", "blockers,drift", 1, func(w *world, ids ...int) {
		w.right = snapshot(rightAccount, w.day, rightIDs[1])
		w.rightStates = []object{state("right", rightIDs[1])}
		w.pairs[1] = ghosts[ids[0]]
	}, false, false},
	{"identity of an absent source", "blockers,drift", 1, func(w *world, ids ...int) {
		w.left = snapshot(leftAccount, w.day, leftIDs[1])
		w.leftStates = []object{state("left", leftIDs[1])}
		w.pairs[0] = ghosts[ids[0]]
	}, false, false},
	{"identity of an absent dependency", "blockers,incomplete-evidence", 1, func(w *world, ids ...int) {
		for _, side := range []object{w.left, w.right} {
			resources(side)[0]["links"] = link(ghosts[ids[0]])
		}
	}, false, false},
	{"unobserved pair", "incomplete-evidence,drift", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			w.pairs = append(w.pairs, ghosts[i], fmt.Sprint("vpc-8888888", i))
		}
	}, false, false},
	{"identity behind an unobserved pair", "incomplete-evidence,drift", 1, func(w *world, ids ...int) {
		w.pairs = append(w.pairs, ghosts[0], fmt.Sprint("vpc-8888888", ids[0]))
	}, false, false},
	{"incomplete coverage", "blockers,incomplete-evidence,drift,ownership-conflicts", 1, func(w *world, _ ...int) {
		w.right["collections"].([]object)[0]["status"] = "incomplete"
	}, true, false},
	{"denied coverage", "blockers,incomplete-evidence,drift,ownership-conflicts", 1, func(w *world, _ ...int) {
		w.right = snapshot(rightAccount, w.day)
		w.right["collections"].([]object)[0]["status"] = "denied"
	}, true, false},
	{"no destination state", "blockers,incomplete-evidence,ownership-conflicts", 1, func(w *world, _ ...int) { w.noDestinationEvidence = true }, true, false},
	{"no lineage", "", 1, func(w *world, _ ...int) { delete(w.leftStates[0], "lineage") }, true, false},
	{"expired decision", "blockers", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			w.rules = append(w.rules, rule(leftIDs[i], "retained", "aws", "2027-03-01"))
		}
	}, false, false},
	{"ambiguous decision", "blockers", 1, func(w *world, ids ...int) {
		id := leftIDs[ids[0]]
		w.rules = []object{rule(id, "retained", "aws", "2027-04-01"), rule(id, "excluded", "aws", "2027-04-01")}
	}, false, false},
	{"unmatched decision", "incomplete-evidence", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			w.rules = append(w.rules, rule(ghosts[i], "retained", "aws", "2027-04-01"))
		}
	}, false, false},
	{"unverified decision", "blockers,incomplete-evidence", 2, func(w *world, ids ...int) {
		for _, i := range ids {
			w.rules = append(w.rules, rule(leftIDs[i], "retained", "aws-cn", "2027-04-01"))
		}
	}, false, false},
	{"stale scan", "stale-evidence,incomplete-evidence,blockers,drift,ownership-conflicts", 1, func(w *world, _ ...int) {
		w.left["provenance"].(object)["completed_at"] = "2027-03-09T11:00:00Z"
		w.left["provenance"].(object)["started_at"] = "2027-03-09T11:00:00Z"
	}, true, false},
	{"future scan", "stale-evidence,incomplete-evidence,blockers,drift,ownership-conflicts", 1, func(w *world, _ ...int) {
		w.right["provenance"].(object)["completed_at"] = "2027-03-10T12:00:01Z"
	}, true, false},
	{"undated scan", "stale-evidence,incomplete-evidence,blockers,drift,ownership-conflicts", 1, func(w *world, _ ...int) {
		w.right["version"] = 1
		delete(w.right, "provenance")
	}, true, false},
	{"stale context", "stale-evidence,incomplete-evidence,blockers,drift,ownership-conflicts", 1, func(w *world, _ ...int) {
		day := w.day
		w.day = "2027-03-01"
		w.leftContext = []object{w.region("us-west-2")}
		w.day = day
	}, true, false},
}

func (v verdict) gate(name string) string {
	for _, g := range v.Gates {
		if g.Name == name {
			return g.Result
		}
	}
	return "absent"
}

// No gate may pass on a problem it covers, whether that is the first of its
// kind, a second one behind the same reason code, or one that replaced another.
func TestAssessNoGateHidesAFinding(t *testing.T) {
	const all = "new-blockers,blockers,ownership-conflicts,incomplete-evidence,stale-evidence,drift,unreviewed-changes"
	history := func(t *testing.T, c injection, before, after []int, noLineage bool) verdict {
		t.Helper()
		old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
		if len(before) > 0 {
			c.inject(old, before...)
		}
		if len(after) > 0 {
			c.inject(now, after...)
		}
		old.noLineage, now.noLineage = noLineage, noLineage
		want := 7
		if len(before)+len(after) == 0 && !noLineage {
			want = 0
		}
		return assess(t, want, now.manifest(old.private()), "--max-age", "24h", "--fail-on", all)
	}
	covered := func(t *testing.T, v verdict, c injection) {
		t.Helper()
		gates := []string{"new-blockers", "unreviewed-changes"}
		if c.gates != "" {
			gates = append(gates, strings.Split(c.gates, ",")...)
		}
		for _, gate := range gates {
			if got := v.gate(gate); got != "fail" && got != "not_evaluable" {
				t.Errorf("%s: %s: %+v", gate, got, v)
			}
		}
		if v.Change == "none" {
			t.Errorf("change=none: %+v", v)
		}
	}
	if v := history(t, injection{}, nil, nil, false); v.Change != "none" || v.Readiness != "review" {
		t.Fatalf("baseline is not clean: %+v", v)
	}
	first, second, both := []int{0}, []int{1}, []int{0, 1}
	for _, c := range injections {
		t.Run(c.name, func(t *testing.T) {
			t.Run("first", func(t *testing.T) { covered(t, history(t, c, nil, first, false), c) })
			if c.blind {
				return
			}
			t.Run("replaced", func(t *testing.T) {
				if c.fixed {
					t.Skip("no second instance")
				}
				covered(t, history(t, c, first, second, false), c)
			})
			if c.max > 1 {
				t.Run("another", func(t *testing.T) { covered(t, history(t, c, first, both, false), c) })
			}
			t.Run("unchanged", func(t *testing.T) {
				if v := history(t, c, first, first, false); v.gate("new-blockers") != "pass" || v.New.Count != 0 {
					t.Errorf("recurring finding reported as new: %+v", v)
				}
			})
			probe := newWorld(t, "2027-03-09")
			if c.inject(probe, 0); probe.crossBound {
				return // workspace bindings require a lineage
			}
			// Without lineages nothing about ownership can be matched. That is
			// uncertainty, not evidence of a change.
			t.Run("unidentified", func(t *testing.T) {
				v := history(t, c, first, first, true)
				covered(t, v, c)
				if v.Change != "unknown" || v.New.Count != 0 || len(v.Limits) == 0 {
					t.Errorf("unidentified findings are not a change: %+v", v)
				}
			})
			if c.max > 1 {
				t.Run("another unidentified", func(t *testing.T) {
					covered(t, history(t, c, first, both, true), c)
				})
			}
		})
	}
}

func TestAssessComparisonNeedsCurrentEvidence(t *testing.T) {
	resolved := func(t *testing.T, day string, args ...string) verdict {
		old := newWorld(t, "2027-03-08")
		old.rightStates = []object{state("right", rightIDs[1])}
		return assess(t, 7, append([]string{newWorld(t, day).manifest(old.private()), "--fail-on", "new-blockers"}, args...)...)
	}
	for _, tc := range []struct {
		name, day string
		args      []string
	}{
		{"future", "2027-03-11", []string{"--max-age", "24h"}},
		{"future without a limit", "2027-03-11", nil},
		{"stale", "2027-03-09", []string{"--max-age", "1h"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if v := resolved(t, tc.day, tc.args...); v.gate("new-blockers") != "not_evaluable" || v.Resolved.Count != 0 || v.Unconfirmed.Count == 0 {
				t.Fatalf("%+v", v)
			}
		})
	}
}

// Evidence from the wrong time supports no conclusion, except that a problem
// it shows is a problem.
func TestAssessOutdatedEvidenceRulesNothingOut(t *testing.T) {
	const gates = "new-blockers,blockers,ownership-conflicts,incomplete-evidence,drift,unreviewed-changes"
	for _, tc := range []struct {
		name, day string
		args      []string
		fails     []string // the evidence itself is the finding
	}{
		{"future", "2027-03-11", nil, []string{"incomplete-evidence"}},
		{"future with a limit", "2027-03-11", []string{"--max-age", "24h"}, []string{"incomplete-evidence"}},
		{"stale", "2027-03-09", []string{"--max-age", "1h"}, []string{"incomplete-evidence"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// One old side is enough: every gate reads both.
			now := newWorld(t, "2027-03-10")
			now.right = snapshot(rightAccount, tc.day, rightIDs...)
			args := append([]string{now.manifest(newWorld(t, "2027-03-08").private()), "--fail-on", gates}, tc.args...)
			v := assess(t, 7, args...)
			for _, g := range v.Gates {
				want := "not_evaluable"
				if slices.Contains(tc.fails, g.Name) {
					want = "fail"
				}
				if g.Result != want {
					t.Errorf("%s: got %s, want %s", g.Name, g.Result, want)
				}
			}
			if v.Readiness != "incomplete" {
				t.Errorf("readiness %s", v.Readiness)
			}
			if !slices.ContainsFunc(v.Limits, func(l struct{ Side, Kind string }) bool {
				return l.Side == "destination" && strings.HasSuffix(l.Kind, "_inventory")
			}) {
				t.Errorf("no limit: %+v", v.Limits)
			}
			// A definite problem stays one.
			resources(now.right)[0]["config"].(object)["cidr"] = "10.99.7.0/24"
			if v := assess(t, 7, append([]string{now.manifest(""), "--fail-on", "drift,ownership-conflicts"}, tc.args...)...); v.gate("drift") != "fail" || v.gate("ownership-conflicts") != "not_evaluable" {
				t.Errorf("%+v", v.Gates)
			}
		})
	}
}

// State for an unseen object is a conflict if a complete scan missed it, or if
// it has two owners, which no scan could explain.
func TestAssessStateOnlyNeedsCoverage(t *testing.T) {
	for _, tc := range []struct {
		name, status, want string
		owners             int
	}{
		{"complete", "complete", "fail", 1},
		{"incomplete", "incomplete", "not_evaluable", 1},
		{"denied", "denied", "not_evaluable", 1},
		{"incomplete with two states", "incomplete", "fail", 2},
		{"denied with two states", "denied", "fail", 2},
		{"unscanned with two states", "", "fail", 2},
		{"unscanned with two addresses in one state", "", "fail", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "2027-03-10")
			c := w.left["collections"].([]object)[0]
			switch tc.status {
			case "":
				if tc.owners == 0 {
					add(w.leftStates[0], w.resource("aws_subnet", "canary1", "subnet-11111111"), w.resource("aws_subnet", "canary2", "subnet-11111111"))
					break
				}
				w.leftStates = append(w.leftStates, state("second"))
				for _, s := range w.leftStates {
					add(s, w.resource("aws_subnet", "canary", "subnet-11111111"))
				}
			default:
				w.leftStates[0] = state("left", append(slices.Clone(leftIDs), ghosts[0])...)
				if tc.owners > 1 {
					w.leftStates = append(w.leftStates, state("second", ghosts[0]))
				}
				if c["status"] = tc.status; tc.status == "denied" {
					c["resources"] = []object{}
				}
			}
			v := assess(t, 7, w.manifest(""), "--fail-on", "ownership-conflicts")
			// A denied scan also hides the objects that have one owner.
			limited := slices.ContainsFunc(v.Limits, func(l struct{ Side, Kind string }) bool {
				return l.Side == "source" && l.Kind == "state_only_without_coverage"
			})
			if v.gate("ownership-conflicts") != tc.want || (v.Conflicts.Count > 0) != (tc.want == "fail") || limited != (tc.want != "fail" || tc.status == "denied") {
				t.Errorf("want %s: %+v", tc.want, v)
			}
			if !v.blocked("source", 0, "state_only") {
				t.Errorf("hid the finding: %+v", v.Blockers)
			}
		})
	}
}

// Reviews written before claims were recorded stay usable, but cannot show
// that an aggregated finding is the same one.
func TestAssessOlderPrivateReview(t *testing.T) {
	older := func(w *world) string {
		path := w.private()
		return rewrite(t, path, func(m object) {
			for _, side := range []object{m, m["destination"].(object)} {
				delete(side["observation"].(object), "claims")
			}
		})
	}
	for _, tc := range []struct {
		name, old, now string
		want           string
	}{
		{"clean", "", "", "pass"},
		{"recurring drift", "drift", "drift", "pass"},
		{"recurring state only", "state only", "state only", "not_evaluable"},
		{"recurring taint", "taint", "taint", "not_evaluable"},
		{"new state only", "", "state only", "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
			for _, c := range injections {
				if c.name == tc.old {
					c.inject(old, 1)
				}
				if c.name == tc.now {
					c.inject(now, 1)
				}
			}
			code := 7
			if tc.want == "pass" {
				code = 0
			}
			if v := assess(t, code, now.manifest(older(old)), "--fail-on", "new-blockers"); v.gate("new-blockers") != tc.want {
				t.Fatalf("want %s: %+v", tc.want, v)
			}
		})
	}
}

func rewrite(t *testing.T, path string, edit func(object)) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m object
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	return evidence{t, t.TempDir()}.write("canary-rewritten.json", m)
}

func TestAssessRejectsInconsistentPrevious(t *testing.T) {
	old := newWorld(t, "2027-03-09")
	old.rightStates = []object{state("right", rightIDs[1])}
	path := old.private()
	now := newWorld(t, "2027-03-10")
	node := func(m object) object {
		return m["destination"].(object)["nodes"].([]any)[0].(object)
	}
	run(t, 0, "assess", "--as-of", asOf, "--manifest", now.manifest(rewrite(t, path, func(object) {})))
	for name, edit := range map[string]func(object){
		"no blocked":        func(m object) { delete(node(m), "blocked") },
		"null blocked":      func(m object) { node(m)["blocked"] = nil },
		"unblocked blocker": func(m object) { node(m)["blocked"] = false },
		"no reasons":        func(m object) { delete(node(m), "reasons") },
		"no states":         func(m object) { delete(node(m), "states") },
		"no ownership":      func(m object) { delete(node(m), "ownership") },
		"clean outcome":     func(m object) { m["exit_code"] = 0 },
	} {
		if out := run(t, 1, "assess", "--as-of", asOf, "--manifest", now.manifest(rewrite(t, path, edit))); !strings.Contains(out, "manifest previous") {
			t.Errorf("%s: %s", name, out)
		}
	}
}

// Claims decide what is recurring, so they must agree with the review.
func TestAssessRejectsInconsistentClaims(t *testing.T) {
	old := newWorld(t, "2027-03-09")
	old.leftStates = append(old.leftStates, state("second", leftIDs[0]))
	path := old.private()
	now := newWorld(t, "2027-03-10")
	claims := func(m object) []any { return m["observation"].(object)["claims"].([]any) }
	set := func(m object, list []any) { m["observation"].(object)["claims"] = list }
	claim := func(reason string, node int) object {
		c := object{"reason": reason, "subject": strings.Repeat("a", 32), "detail": strings.Repeat("b", 32)}
		if node != 0 {
			c["node"] = node
		}
		return c
	}
	inject := func(c object) func(object) {
		return func(m object) { set(m, append(claims(m), c)) }
	}
	run(t, 0, "assess", "--as-of", asOf, "--manifest", now.manifest(rewrite(t, path, func(object) {})))
	for name, edit := range map[string]func(object){
		"side reason absent":                inject(claim("state_only", 0)),
		"node reason absent":                inject(claim("duplicate_ownership", 2)),
		"node absent":                       inject(claim("duplicate_ownership", 99)),
		"negative node":                     inject(claim("duplicate_ownership", -1)),
		"node reason on the side":           inject(claim("duplicate_ownership", 0)),
		"unknown reason":                    inject(claim("canary", 0)),
		"no subject":                        inject(object{"reason": "duplicate_ownership", "node": 1}),
		"not a digest":                      inject(object{"reason": "duplicate_ownership", "node": 1, "subject": "canary"}),
		"repeated":                          func(m object) { set(m, append(claims(m), claims(m)[0])) },
		"missing":                           func(m object) { set(m, claims(m)[:1]) },
		"empty":                             func(m object) { set(m, []any{}) },
		"omitted but present":               func(m object) { m["observation"].(object)["claims_omitted"] = 1000000 },
		"unresolved state without a reason": func(m object) { m["observation"].(object)["unresolved_claims"] = 1 },
		"negative unresolved state":         func(m object) { m["observation"].(object)["unresolved_claims"] = -1 },
		"few omitted": func(m object) {
			delete(m["observation"].(object), "claims")
			m["observation"].(object)["claims_omitted"] = 1
		},
	} {
		if out := run(t, 1, "assess", "--as-of", asOf, "--manifest", now.manifest(rewrite(t, path, edit))); !strings.Contains(out, "manifest previous") {
			t.Errorf("%s: %s", name, out)
		}
	}
	// The comparison rows must agree with the resources they describe as well.
	for name, edit := range map[string]func(object){
		"unmarked drift": func(m object) {
			m["changes"] = append(m["changes"].([]any), object{"type": "aws_vpc", "source_item": 2, "destination_item": 2, "field": "cidr", "kind": "drift"})
		},
		"unmarked gap": func(m object) {
			m["changes"] = append(m["changes"].([]any), object{"type": "aws_vpc", "field": "presence", "kind": "unknown"})
		},
	} {
		if out := run(t, 1, "assess", "--as-of", asOf, "--manifest", now.manifest(rewrite(t, path, edit))); !strings.Contains(out, "manifest previous") {
			t.Errorf("%s: %s", name, out)
		}
	}
}

func TestAssessVanishedSideFinding(t *testing.T) {
	old := newWorld(t, "2027-03-09")
	old.leftStates[0] = state("left", append(slices.Clone(leftIDs), ghosts...)...)
	previous := old.private()
	if v := assess(t, 0, newWorld(t, "2027-03-10").manifest(previous)); v.Resolved.Count+v.Unconfirmed.Count == 0 || v.Change != "changed" {
		t.Errorf("lost a former blocker: %+v", v)
	}
	// One of two remains. Neither the change nor the former one may be lost.
	now := newWorld(t, "2027-03-10")
	now.leftStates[0] = state("left", append(slices.Clone(leftIDs), ghosts[1])...)
	if v := assess(t, 0, now.manifest(previous), "--fail-on", "new-blockers"); v.Unconfirmed.Count != 1 || v.Recurring.Count != 1 || v.Change != "changed" {
		t.Errorf("%+v", v)
	}
}

func TestAssessFlagErrors(t *testing.T) {
	const private = "/private/canary.tfstate\n::add-mask::canary"
	path := newWorld(t, "2027-03-10").manifest("")
	for _, args := range [][]string{
		{"--max-age", private}, {"--max-age=" + private}, {"--" + private}, {"-" + private}, {"--canary=" + private},
		{"--=canary"}, {"-canary"}, {"--manifest"},
		{"--fail-on", "drift\nblockers"}, {"--fail-on", "drift\n"}, {"--fail-on", "drift,"}, {"--fail-on", ","},
		{"--fail-on", " drift"}, {"--fail-on", `"drift"`}, {"--fail-on", "drift,drift"}, {"--fail-on", "drift", "--fail-on", "drift"},
		{"--fail-on", private},
	} {
		if out := run(t, 1, append([]string{"assess", "--manifest", path}, args...)...); strings.Contains(out, "::") || strings.Contains(out, "\n") {
			t.Errorf("%q: %q", args, out)
		}
	}
	// Other commands keep their own diagnostics.
	if code, out := execute(io.Discard, "migration-diff", "--unexpected"); code != 1 || !strings.Contains(out, "--unexpected") {
		t.Errorf("%d %s", code, out)
	}
}

func TestAssessManifestBehindLink(t *testing.T) {
	good := newWorld(t, "2027-03-10")
	path := good.manifest("")
	want := run(t, 0, "assess", "--as-of", asOf, "--manifest", path)
	target := filepath.Join(filepath.Dir(path), "sub")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	// Decoys with the same names sit where a lexical ".." would lead.
	decoy := newWorld(t, "2027-03-10")
	decoy.rightStates = []object{state("right")}
	cwd := filepath.Dir(decoy.manifest(""))
	if err := os.Symlink(target, filepath.Join(cwd, "link")); err != nil {
		t.Skip(err)
	}
	t.Chdir(cwd)
	sep := string(filepath.Separator)
	through := "link" + sep + ".." + sep
	if got := run(t, 0, "assess", "--as-of", asOf, "--manifest", through+"canary-manifest.json"); got != want {
		t.Errorf("read evidence from another directory: %s", got)
	}
	// The same applies to a listed path.
	var m object
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &m) != nil {
		t.Fatal(err)
	}
	m["destination"].(object)["states"] = []string{through + "canary-right-0.tfstate"}
	mixed := evidence{t, cwd}
	for _, name := range []string{"canary-left.json", "canary-right.json", "canary-left-0.tfstate", "canary-pairs.json"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatal(err)
		}
		mixed.write(name, string(data))
	}
	if got := run(t, 0, "assess", "--as-of", asOf, "--manifest", mixed.write("canary-mixed.json", m)); got != want {
		t.Errorf("collapsed a listed path: %s", got)
	}
}

// The documented workflow must never store a file that this run did not write.
func TestDocumentedWorkflow(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	doc, err := os.ReadFile("../../../docs/assurance.md")
	if err != nil {
		t.Fatal(err)
	}
	step := func(name string) (script, condition string) {
		_, rest, ok := strings.Cut(string(doc), "- name: "+name+"\n")
		if !ok {
			t.Fatalf("no step %q", name)
		}
		block := regexp.MustCompile(`(?s)^(.*?)        run: \|\n((?:          .*?\n|\n)+)`).FindStringSubmatch(rest)
		if block == nil {
			t.Fatalf("no script in %q", name)
		}
		return regexp.MustCompile(`(?m)^          `).ReplaceAllString(block[2], ""), block[1]
	}
	assessStep, _ := step("Assess")
	storeStep, condition := step("Store the private review for next time")
	if !strings.Contains(condition, "!cancelled()") || !strings.Contains(condition, "env.NEXT_REVIEW != ''") {
		t.Fatalf("condition not modelled by this test: %s", condition)
	}
	for _, tc := range []struct {
		name          string
		code          int
		writes, stale bool
		stored        bool
	}{
		{"passed", 0, true, false, true},
		{"gate failed", 7, true, false, true},
		{"error", 1, false, false, false},
		{"error beside an old review", 1, false, true, false},
		{"killed", 137, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			evidenceDir := filepath.Join(dir, "evidence")
			if err := os.Mkdir(evidenceDir, 0o700); err != nil {
				t.Fatal(err)
			}
			files := evidence{t, dir}
			next := filepath.Join(evidenceDir, "current-review.json")
			if tc.stale {
				files.write("evidence/current-review.json", "stale")
			}
			stub := "#!/usr/bin/env bash\necho '# Migration assessment'\n"
			if tc.writes {
				stub += "while (( $# )); do [[ $1 != --private-report ]] || echo fresh > \"$2\"; shift; done\n"
			}
			files.write("terraformer-review", stub+fmt.Sprintf("exit %d\n", tc.code))
			files.write("your-private-upload", "#!/usr/bin/env bash\necho canary; echo canary >&2; cp \"$1\" "+filepath.Join(dir, "stored")+"\n")
			for _, name := range []string{"terraformer-review", "your-private-upload"} {
				if err := os.Chmod(filepath.Join(dir, name), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			shell := func(script string, env ...string) (int, string) {
				cmd := exec.Command(bash, "-e", "-c", script)
				cmd.Dir = dir
				cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + dir, "EVIDENCE=" + evidenceDir,
					"GITHUB_STEP_SUMMARY=" + filepath.Join(dir, "summary"), "GITHUB_ENV=" + filepath.Join(dir, "env")}, env...)
				out, _ := cmd.CombinedOutput()
				return cmd.ProcessState.ExitCode(), string(out)
			}
			code, out := shell(assessStep)
			if code != tc.code || out != "" {
				t.Fatalf("exit %d, log %q", code, out)
			}
			if summary, _ := os.ReadFile(filepath.Join(dir, "summary")); !strings.Contains(string(summary), "# Migration assessment") {
				t.Error("no summary")
			}
			env, _ := os.ReadFile(filepath.Join(dir, "env"))
			if value, ok := strings.CutPrefix(strings.TrimSpace(string(env)), "NEXT_REVIEW="); ok && value != "" {
				if value != next {
					t.Fatalf("stores %q", value)
				}
				if code, out := shell(storeStep, "NEXT_REVIEW="+value); code != 0 || strings.Contains(out, "canary") {
					t.Fatalf("exit %d, log %q", code, out)
				}
			}
			stored, err := os.ReadFile(filepath.Join(dir, "stored"))
			if (err == nil) != tc.stored || tc.stored && string(stored) != "fresh\n" {
				t.Fatalf("stored %q %v", stored, err)
			}
		})
	}
}

// A list too long to keep must not take the uncertainty with it.
func TestAssessOmittedClaimsKeepUnresolvedState(t *testing.T) {
	w := newWorld(t, "2027-03-10")
	for _, c := range injections {
		if c.name == "opposite claim that matches no row" {
			c.inject(w, 0)
		}
	}
	for i := range 100_000 {
		add(w.rightStates[0], w.resource("aws_iam_role", fmt.Sprint("canary", i), fmt.Sprint("canary", i)))
	}
	v := assess(t, 7, w.manifest(""), "--fail-on", "ownership-conflicts")
	if v.gate("ownership-conflicts") != "not_evaluable" {
		t.Errorf("%+v", v.Gates)
	}
}
