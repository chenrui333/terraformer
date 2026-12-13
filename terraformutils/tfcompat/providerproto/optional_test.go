// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/msgpack"
)

func TestDecodeMixedOptionalPanels(t *testing.T) {
	panel := cty.ObjectWithOptionalAttrs(map[string]cty.Type{"caption": cty.String}, []string{"caption"})
	schema := cty.List(cty.ObjectWithOptionalAttrs(map[string]cty.Type{"text": cty.List(panel)}, []string{"text"}))
	want := cty.ListVal([]cty.Value{
		cty.ObjectVal(map[string]cty.Value{"text": cty.NullVal(cty.List(panel.WithoutOptionalAttributesDeep()))}),
		cty.ObjectVal(map[string]cty.Value{"text": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"caption": cty.StringVal("example")})})}),
	})
	packed, err := msgpack.Marshal(want, want.Type())
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []struct {
		packed, json []byte
	}{{packed, nil}, {nil, []byte(`[{"text":null},{"text":[{"caption":"example"}]}]`)}} {
		got, err := decodeDynamicValue(&tfplugin5.DynamicValue{Msgpack: payload.packed, Json: payload.json}, schema)
		if err != nil || !got.RawEquals(want) {
			t.Errorf("protocol 5 lost nested optional values: %s, %v", got.GoString(), err)
		}
		got, err = decodeDynamicValue6(&tfplugin6.DynamicValue{Msgpack: payload.packed, Json: payload.json}, schema)
		if err != nil || !got.RawEquals(want) {
			t.Errorf("protocol 6 lost nested optional values: %s, %v", got.GoString(), err)
		}
	}
}
