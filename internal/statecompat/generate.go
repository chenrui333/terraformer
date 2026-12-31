// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
	"github.com/zclconf/go-cty/cty"
)

// resourceName is what an import calls the resource "example".
var resourceName = terraformutils.TfSanitize("example")

// output is what Terraformer writes for one resource.
type output struct {
	config   []byte
	instance terraformutils.TfInstanceV4
}

// errSkipped means that a service refuses to import the resource.
var errSkipped = errors.New("the service does not import this resource")

var errHookCrashed = errors.New("the hook crashed")

// generate passes a refreshed state through the same steps as an import. The
// service can be nil, which leaves out its own changes.
func (s *subject) generate(state cty.Value, rules Rules, service terraformutils.ServiceGenerator) (out output, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("panic: %v", cause)
		}
	}()
	wrapper := s.Plugin.Wrapper()
	schema := wrapper.GetSchema()
	resourceSchema := schema.ResourceTypes[s.kind]
	r := terraformutils.NewSimpleResource("example", "example", s.kind, s.Provider, rules.Empty)
	r.IgnoreKeys = slices.Clone(rules.Ignore)
	r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(state, schema.ResourceType(resourceSchema.Block), int(resourceSchema.Version))
	if s.ImportID != nil {
		r.InstanceState.ID = cmp.Or(s.ImportID(s.kind, r.InstanceState.TypedAttributes), r.InstanceState.ID)
	}
	resources := []terraformutils.Resource{r}
	if err := terraformutils.PopulateIgnoreKeys(resources, wrapper); err != nil {
		return output{}, err
	}
	if err := s.addFields(&resources[0], rules.Fields, wrapper); err != nil {
		return output{}, err
	}
	if service == nil {
		service = &plainService{}
	}
	service.SetResources(resources)
	skips := new(importreport.Skips)
	service.CollectSkips(skips)
	mapping := terraformutils.NewProvidersMapping(nil)
	mapping.AddService("example", service)
	report := importreport.New()
	mapping.Convert(context.Background(), wrapper, report, 0)
	if report.HasIncompleteSince(0) {
		event := report.Events[0]
		switch refusal, hook := strings.CutPrefix(event.Error, "post-convert hook: "); {
		case hook && event.Reason == importreport.ReasonInternal:
			return output{}, fmt.Errorf("%w: %s", errHookCrashed, refusal)
		case hook: // It asks for a real object, or refuses a value.
			return output{}, skipped{": " + refusal, causeRefusal}
		}
		return output{}, errors.New("the conversion failed: " + event.Error)
	}
	rows := service.GetResources()
	if len(rows) == 0 {
		return output{}, skipped{cause: causeOfSkip(skips.All())}
	}
	var config bytes.Buffer
	if err := terraformutils.WriteHCLResources(&config, rows[:1], true); err != nil {
		return output{}, err
	}
	return output{config.Bytes(), terraformutils.NewTfState(rows[:1]).Resources[0].Instances[0]}, nil
}

// addFields sets the arguments that discovery writes itself. If the source does
// not show a value, it is the one in the state: a reference to another object
// stands for it, and a value from a list should be the same as from a read.
func (s *subject) addFields(r *terraformutils.Resource, fields map[string]json.RawMessage, wrapper *providerwrapper.ProviderWrapper) error {
	if len(fields) == 0 {
		return nil
	}
	converted, attributes := *r, map[string]any{}
	if err := converted.ConvertTFstate(wrapper); err != nil {
		return err
	}
	if len(r.InstanceState.TypedAttributes) != 0 {
		var err error
		if attributes, err = typedjson.UnmarshalObject(r.InstanceState.TypedAttributes); err != nil {
			return err
		}
	}
	for name, raw := range fields {
		if string(raw) != "null" {
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				return err
			}
			r.AdditionalFields[name] = value
			continue
		}
		if s.block.Attributes[name] == nil && s.block.BlockTypes[name] == nil {
			if !slices.Contains([]string{"depends_on", "lifecycle", "provider"}, name) {
				s.hidden[name] = true // Only a hook reads it, so no value here can stand for it.
			}
			continue
		}
		s.assumed[name] = true
		if _, written := converted.Item[name]; written {
			continue
		}
		value := attributes[name]
		if attr := s.block.Attributes[name]; attr != nil && attr.Type == cty.DynamicPseudoType {
			if typed, ok := value.(map[string]any); ok {
				value = typed["value"] // State names the type next to it.
			}
		}
		if value = withoutNulls(value); s.block.BlockTypes[name] != nil {
			if list, ok := value.([]any); ok && len(list) == 0 {
				value = nil
			}
		}
		if value != nil {
			r.AdditionalFields[name] = value
		}
	}
	return nil
}

func withoutNulls(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if value[key] = withoutNulls(field); value[key] == nil {
				delete(value, key)
			}
		}
	case []any:
		blocks := make([]map[string]any, len(value)) // Discovery builds blocks like this.
		for i := range value {
			value[i] = withoutNulls(value[i])
			if blocks[i], _ = value[i].(map[string]any); blocks[i] == nil {
				blocks = nil
				break
			}
		}
		if len(blocks) != 0 {
			return blocks
		}
	}
	return value
}

// A plainService shows what the shared code writes for every value, so it leaves
// credentials alone. The owning service applies the rules for them.
type plainService struct{ terraformutils.Service }

func (*plainService) ApplyCredentialRules() error { return nil }

// checkSensitivePaths follows each sensitive path like Terraform, which refuses
// a state with a path that its value does not have.
func checkSensitivePaths(instance terraformutils.TfInstanceV4, value cty.Value) error {
	if instance.SensitiveAttributes == nil {
		return nil
	}
	raw, err := json.Marshal(instance.SensitiveAttributes)
	if err != nil {
		return err
	}
	var paths [][]struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(raw, &paths); err != nil {
		return err
	}
	for _, steps := range paths {
		var path cty.Path
		for _, step := range steps {
			if step.Type == "get_attr" {
				var name string
				if err := json.Unmarshal(step.Value, &name); err != nil {
					return err
				}
				path = path.GetAttr(name)
				continue
			}
			var key struct {
				Value any    `json:"value"`
				Type  string `json:"type"`
			}
			if err := json.Unmarshal(step.Value, &key); err != nil {
				return err
			}
			if number, ok := key.Value.(float64); ok {
				path = path.IndexInt(int(number))
			} else {
				path = path.IndexString(fmt.Sprint(key.Value))
			}
		}
		if _, err := path.Apply(value); err != nil {
			return fmt.Errorf("sensitive path: %w", err)
		}
	}
	return nil
}
