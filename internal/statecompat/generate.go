// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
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
func generate(wrapper *providerwrapper.ProviderWrapper, provider, kind string, state cty.Value, allowEmpty []string, service terraformutils.ServiceGenerator) (out output, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("panic: %v", cause)
		}
	}()
	schema := wrapper.GetSchema()
	resourceSchema := schema.ResourceTypes[kind]
	r := terraformutils.NewSimpleResource("example", "example", kind, provider, allowEmpty)
	r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(state, schema.ResourceType(resourceSchema.Block), int(resourceSchema.Version))
	resources := []terraformutils.Resource{r}
	if err := terraformutils.PopulateIgnoreKeys(resources, wrapper); err != nil {
		return output{}, err
	}
	if service == nil {
		service = &plainService{}
	}
	service.SetResources(resources)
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
			return output{}, fmt.Errorf("%w: %s", errSkipped, refusal)
		}
		return output{}, errors.New("the conversion failed: " + event.Error)
	}
	rows := service.GetResources()
	if len(rows) == 0 {
		return output{}, errSkipped
	}
	var config bytes.Buffer
	if err := terraformutils.WriteHCLResources(&config, rows[:1], true); err != nil {
		return output{}, err
	}
	return output{config.Bytes(), terraformutils.NewTfState(rows[:1]).Resources[0].Instances[0]}, nil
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
