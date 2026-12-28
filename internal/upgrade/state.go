// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/statefile"
)

// A digest compares values without keeping them.
type digest [16]byte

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
	provider   string
	filled     string              // names of attributes with a value, joined by spaces
	keys       map[string][]string // of watched maps with values
	credential bool                // current rules would leave it out
	foreign    bool                // it belongs to another service
	forgotten  bool                // the new configuration has a removed block that keeps the object
	tainted    bool
	deposed    bool
	leftover   string // key of a deposed object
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
			if value != "" && (!size || value != "0") && !slices.Contains(filled, name) {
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

// class returns one name for all types that can stand for the same object.
func class(typ string) string {
	switch typ {
	// DocumentDB and Neptune use the RDS API and share its names and ARNs.
	case "aws_docdb_cluster", "aws_neptune_cluster":
		return "aws_rds_cluster"
	case "aws_docdb_cluster_instance", "aws_neptune_cluster_instance", "aws_rds_cluster_instance":
		return "aws_db_instance"
	case "aws_docdb_cluster_parameter_group", "aws_neptune_cluster_parameter_group":
		return "aws_rds_cluster_parameter_group"
	case "aws_neptune_parameter_group":
		return "aws_db_parameter_group"
	case "aws_docdb_event_subscription", "aws_neptune_event_subscription":
		return "aws_db_event_subscription"
	case "aws_neptune_cluster_endpoint":
		return "aws_rds_cluster_endpoint"
	}
	return versionSuffix.ReplaceAllString(adoption.Canonical(typ), "")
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
	kind := class(typ)
	found.raw, found.opaque = digestOf(id), opaqueID.MatchString(id)
	if !strings.HasPrefix(typ, "aws_") {
		found.key = digestOf(kind, id)
		return found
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

// compatible reports that nothing shows two different objects.
func (a *identity) compatible(b *identity) bool {
	differ := func(a, b digest) bool { return a != digest{} && b != digest{} && a != b }
	return a.key == b.key && !differ(a.scope, b.scope) && !differ(a.region, b.region)
}

// sameARN reports that two resources have one ARN, which no other object has.
func (a *identity) sameARN(b *identity) bool {
	return a.compatible(b) && a.arn != digest{} && a.arn == b.arn
}

// proves reports that an old and a new resource stand for one object. A small ID
// alone does not: it can repeat under another parent, region or account.
func (o *object) proves(n *object) bool {
	return o.opaque || o.sameARN(&n.identity) || o.attributes == n.attributes
}

// same reports proof that two resources of one side stand for one object.
// Another folder or provider can be another account, where an object can have
// the same attributes.
func (o *object) same(other *object) bool {
	return o.sameARN(&other.identity) || o.compatible(&other.identity) && o.typ == other.typ && o.root == other.root &&
		o.provider == other.provider && o.attributes != digest{} && o.attributes == other.attributes
}
