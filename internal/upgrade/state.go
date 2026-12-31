// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/statefile"
)

// A digest compares values without keeping them.
type digest [16]byte

//go:noinline
func digestOf(parts ...string) (d digest) {
	h := sha256.New()
	for _, part := range parts {
		_, _ = io.WriteString(h, strconv.Itoa(len(part))+":"+part)
	}
	copy(d[:], h.Sum(nil))
	return d
}

// identity says which remote object a resource stands for.
type identity struct {
	key    digest // type class and ID, zero without an ID
	raw    digest // the ID alone, for a change of type
	arn    digest
	scope  digest // partition, account and region of the ARN
	region digest // attribute of AWS provider 6
	opaque bool   // a service generated the ID, so another type hardly has it
}

// An object is one instance in state.
type object struct {
	address, base, typ string // base has no index
	root               int32
	identity
	attributes digest
	hashes     [2]uint64 // of the ID and the ARN, to compare with configuration
	provider   string
	filled     string              // names of attributes with a value, joined by spaces
	keys       map[string][]string // of watched maps with values
	credential bool                // current rules would leave it out
	foreign    bool                // it belongs to another service
	forgotten  bool                // the new configuration has a removed block that keeps the object
	tainted    bool
	deposed    bool
	leftover   string // key of a deposed object
	planned    bool   // a plan started from it and has the new configuration
}

var errState = errors.New("state cannot be read")

type stateResource struct {
	Module, Mode, Type, Name, Provider string
	Instances                          []struct {
		Provider     string            `json:"provider"`
		Index        any               `json:"index_key"`
		Deposed      string            `json:"deposed"`
		Status       string            `json:"status"`
		Attributes   json.RawMessage   `json:"attributes"`
		Flat         map[string]string `json:"attributes_flat"`
		Dependencies []string          `json:"dependencies"`
	}
}

// readState visits one managed instance at a time. An error can come after
// some of them.
func readState(ctx context.Context, src io.Reader, visit func(*object, []string)) error {
	var index statefile.Index
	err := statefile.Walk(ctx, src, &index, func(dec *json.Decoder) error {
		var r stateResource
		if dec.Decode(&r) != nil || r.Mode != "managed" && r.Mode != "data" || r.Type == "" || r.Name == "" || r.Instances == nil {
			return errState
		}
		if r.Mode == "data" {
			return nil
		}
		base := r.Type + "." + r.Name
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for i := range r.Instances {
			in := &r.Instances[i]
			o := object{address: base, base: base, typ: r.Type, provider: r.Provider + in.Provider, tainted: in.Status == "tainted", deposed: in.Deposed != "", leftover: in.Deposed}
			switch k := in.Index.(type) {
			case nil:
			case float64:
				o.address += "[" + strconv.FormatFloat(k, 'f', -1, 64) + "]"
			case string:
				o.address += "[" + strconv.Quote(k) + "]"
			default:
				return errState
			}
			if in.Status != "" && !o.tainted {
				return errState
			}
			if err := o.describe(in.Attributes, in.Flat); err != nil {
				return err
			}
			visit(&o, in.Dependencies)
		}
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Encrypted OpenTofu state and other formats have no version 4.
	if err != nil || index.Version != 4 || !index.Resources {
		return errState
	}
	return nil
}

func (o *object) describe(raw jsontext.Value, flat map[string]string) error {
	if len(raw) == 0 || raw.Kind() == jsontext.KindNull {
		raw = nil
	}
	texts := make(map[string]string, 8)
	var filled []string
	if raw != nil {
		if raw.Kind() != jsontext.KindBeginObject || raw.Compact() != nil {
			return errState
		}
		o.attributes = digestOf(string(raw))
		d := jsontext.NewDecoder(strings.NewReader(string(raw)))
		if members(d, func(name string) error {
			value, err := d.ReadValue()
			if err != nil {
				return err
			}
			if !empty(value) {
				filled = append(filled, name)
			}
			switch name {
			case "manifest":
				if o.typ == "kubernetes_manifest" && texts["id"] == "" {
					texts["id"] = manifestID(value)
				}
			case "id", "arn", "region", "engine", "family":
				var text string
				if value.Kind() == jsontext.KindString && jsonv2.Unmarshal(value, &text) == nil {
					texts[name] = text
				}
			default:
				if watched(o.typ, name) != nil {
					var entries map[string]jsontext.Value
					if jsonv2.Unmarshal(value, &entries) == nil {
						for key := range entries {
							o.hold(name, key)
						}
					}
				}
			}
			return nil
		}) != nil {
			return errState
		}
	} else {
		for _, name := range []string{"id", "arn", "region", "engine", "family"} {
			texts[name] = flat[name]
		}
		for path, value := range flat {
			name, key, nested := strings.Cut(path, ".")
			if nested && key != "%" && watched(o.typ, name) != nil {
				o.hold(name, key)
			}
			size := strings.HasSuffix(key, "#") || strings.HasSuffix(key, "%")
			if value != "" && (!size || value != "0") && !contains(filled, name) {
				filled = append(filled, name)
			}
		}
		if len(flat) != 0 {
			data, err := jsonv2.Marshal(flat, jsonv2.Deterministic(true))
			if err != nil {
				return errState
			}
			o.attributes = digestOf(string(data))
		}
	}
	slices.Sort(filled)
	o.filled = strings.Join(filled, " ")
	o.identity = identify(o.typ, texts["id"], texts["arn"], texts["region"])
	for i, name := range []string{"id", "arn"} {
		if texts[name] != "" {
			o.hashes[i] = hashText(texts[name])
		}
	}
	o.foreign = otherEngine(o.typ, texts["engine"], texts["family"])
	if rule := credentials.For(o.typ); rule.Applies() {
		views, err := credentials.Views(flat, raw)
		if err != nil {
			return errState
		}
		o.credential = slices.ContainsFunc(views, rule.Unsafe)
	}
	return nil
}

// manifestID names the object of a kubernetes_manifest, which has no ID in
// state. The API version is not a part of it: a cluster serves one object under
// several versions. The object can still be in another cluster.
func manifestID(raw jsontext.Value) string {
	type body struct { // in a plan
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	var m struct {
		body
		Value *body `json:"value"` // in state, next to its type
	}
	if jsonv2.Unmarshal(raw, &m) != nil {
		return ""
	}
	if m.Value != nil {
		m.body = *m.Value
	}
	if m.Kind == "" || m.Metadata.Name == "" {
		return ""
	}
	group, _, grouped := strings.Cut(m.APIVersion, "/")
	if !grouped {
		group = "" // the core API has only a version
	}
	return strings.Join([]string{group, m.Kind, m.Metadata.Namespace, m.Metadata.Name}, "/")
}

func (o *object) hold(name, key string) {
	if o.keys == nil {
		o.keys = make(map[string][]string)
	}
	o.keys[name] = append(o.keys[name], key)
}

// IDs that a service generates. A name or a number can repeat under another
// parent, account or region.
var opaqueID = lazyregexp.New(`^(arn:|/subscriptions/|projects/)|^([a-z]+-)?[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$|^([a-z]+-)*[0-9a-f]{17,}$`)

var versionSuffix = lazyregexp.New(`_v[0-9]+$`)

// kindOf returns one name for all types that can stand for the same object.
func kindOf(typ string) string {
	if class := adoption.DatabaseClass(typ); class != "" {
		return class
	}
	switch typ {
	case "aws_docdb_event_subscription", "aws_neptune_event_subscription":
		return "aws_db_event_subscription"
	case "aws_neptune_cluster_endpoint":
		return "aws_rds_cluster_endpoint"
	// 0.22.0 and earlier wrote scripted monitors with the type of simple ones.
	case "newrelic_synthetics_script_monitor":
		return "newrelic_synthetics_monitor"
	}
	return versionSuffix.ReplaceAllString(adoption.Canonical(typ), "")
}

// nameOf returns one name for all names of a type. Unlike other types for the
// same object, they have the same arguments.
func nameOf(typ string) string {
	if strings.HasPrefix(typ, "aws_docdb_") || strings.HasPrefix(typ, "aws_neptune_") {
		return typ // of another service than the RDS type with the same objects
	}
	return versionSuffix.ReplaceAllString(adoption.Canonical(typ), "")
}

// monitorID returns the ID that both forms have: the New Relic provider also
// accepts the base64 text of account|SYNTH|MONITOR|ID.
func monitorID(id string) string {
	text, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(id, "="))
	if err != nil {
		return id
	}
	if parts := strings.Split(string(text), "|"); len(parts) == 4 && parts[1] == "SYNTH" && parts[2] == "MONITOR" {
		return parts[3]
	}
	return id
}

// otherEngine reports a database of another service. Terraformer 0.21.0 and
// earlier wrote every RDS cluster as DocumentDB and Neptune too.
func otherEngine(typ, engine, family string) bool {
	for _, service := range []string{"docdb", "neptune"} {
		if strings.HasPrefix(typ, "aws_"+service+"_") {
			return engine != "" && engine != service || family != "" && !strings.HasPrefix(family, service)
		}
	}
	return false
}

func identify(typ, id, arn, region string) (found identity) {
	if id == "" {
		return found
	}
	kind := kindOf(typ)
	found.raw = digestOf(id)
	if kind == "newrelic_synthetics_monitor" {
		id = monitorID(id)
	}
	found.opaque = opaqueID.MatchString(id)
	if !strings.HasPrefix(typ, "aws_") {
		found.key = digestOf(kind, id)
		return found
	}
	if arns().argument[typ] {
		arn = "" // It names another object, which many can share.
	}
	if arn == "" && strings.HasPrefix(id, "arn:") {
		arn = id
	}
	if parts := strings.SplitN(arn, ":", 6); len(parts) == 6 {
		found.arn = digestOf(arn)
		if parts[3] != "" || parts[4] != "" {
			found.scope = digestOf(parts[1], parts[3], parts[4])
		}
		switch kind {
		// The IDs of these types are names, or in 0.20.0 and earlier the
		// account that read the organization. The ARN is the object.
		case "aws_rds_cluster", "aws_db_instance", "aws_rds_cluster_parameter_group", "aws_db_parameter_group", "aws_db_event_subscription",
			"aws_db_subnet_group", "aws_rds_cluster_endpoint", "aws_organizations_organization":
			id, found.opaque = arn, true
		}
	}
	if region != "" {
		found.region = digestOf(region)
	}
	found.key = digestOf(kind, id)
	return found
}

// This file says what the arn attribute of a type means. The provider schema
// decides, and tests/providers/qualify.py compares the file with the pinned one.
//
//go:embed arns.json
var arnsFile []byte

type arnTypes struct {
	argument map[string]bool // the user sets it, and it names another object
	identity map[string]bool // it alone is the resource identity of the provider
}

var arns = sync.OnceValue(func() arnTypes {
	var table struct{ Argument, Identity []string }
	if err := json.Unmarshal(arnsFile, &table); err != nil {
		panic("invalid list of ARNs: " + err.Error())
	}
	set := func(list []string) map[string]bool {
		types := make(map[string]bool, len(list))
		for _, typ := range list {
			types[typ] = true
		}
		return types
	}
	return arnTypes{set(table.Argument), set(table.Identity)}
})

// compatible reports that nothing shows two different objects.
//
//go:noinline
func (a *identity) compatible(b *identity) bool {
	differ := func(a, b digest) bool { return a != digest{} && b != digest{} && a != b }
	return a.key == b.key && !differ(a.scope, b.scope) && !differ(a.region, b.region)
}

// sameARN reports that two resources have one ARN, which no other object has.
func (a *identity) sameARN(b *identity) bool {
	return a.compatible(b) && a.arn != digest{} && a.arn == b.arn
}

// proves reports that an old and a new resource stand for one object. A small ID
// alone does not: it can repeat under another parent, region or account. The ID
// can differ if the ARN is the identity of both.
func (o *object) proves(n *object) bool {
	return o.opaque || o.sameARN(&n.identity) || o.oneARN(n) || o.attributes == n.attributes
}

// oneARN reports equal ARNs of types that the provider itself identifies by it.
func (o *object) oneARN(n *object) bool {
	return o.arn != digest{} && o.arn == n.arn && arns().identity[o.typ] && arns().identity[n.typ] && kindOf(o.typ) == kindOf(n.typ)
}

// same reports proof that two resources of one side stand for one object.
// Another folder or provider can be another account, where an object can have
// the same attributes.
func (o *object) same(other *object) bool {
	return o.sameARN(&other.identity) || o.compatible(&other.identity) && o.typ == other.typ && o.root == other.root &&
		o.provider == other.provider && o.attributes != digest{} && o.attributes == other.attributes
}
