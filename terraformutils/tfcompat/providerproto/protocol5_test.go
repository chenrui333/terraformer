// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// One client reads both protocols with the messages of version 6. Any other
// difference in their encoding would be read wrongly without an error.
func TestProtocolsShareTheirEncoding(t *testing.T) {
	five := tfplugin5.File_tfplugin5_proto.Services().ByName("Provider").Methods()
	six := tfplugin6.File_tfplugin6_proto.Services().ByName("Provider").Methods()
	if five.Len() != len(protocol5Methods) || six.Len() != len(protocol5Methods) {
		t.Fatalf("%d and %d methods, but %d names", five.Len(), six.Len(), len(protocol5Methods))
	}
	name := func(m protoreflect.MethodDescriptor) string {
		return fmt.Sprintf("/%s/%s", m.Parent().FullName(), m.Name())
	}
	differences := map[string]bool{}
	seen := map[protoreflect.FullName]bool{}
	var compare func(a, b protoreflect.MessageDescriptor)
	compare = func(a, b protoreflect.MessageDescriptor) {
		if seen[a.FullName()] {
			return
		}
		seen[a.FullName()] = true
		numbers := map[protoreflect.FieldNumber]bool{}
		for _, message := range []protoreflect.MessageDescriptor{a, b} {
			for i := range message.Fields().Len() {
				numbers[message.Fields().Get(i).Number()] = true
			}
		}
		for number := range numbers {
			x, y := a.Fields().ByNumber(number), b.Fields().ByNumber(number)
			if x == nil || y == nil || x.Name() != y.Name() || x.Kind() != y.Kind() || x.Cardinality() != y.Cardinality() || x.IsMap() != y.IsMap() {
				differences[fmt.Sprintf("%s %d", b.FullName(), number)] = true
				continue
			}
			if x.Message() != nil {
				compare(x.Message(), y.Message())
			}
			if x.Enum() != nil {
				for i := range max(x.Enum().Values().Len(), y.Enum().Values().Len()) {
					if v, w := x.Enum().Values().Get(i), y.Enum().Values().Get(i); v.Name() != w.Name() || v.Number() != w.Number() {
						t.Errorf("%s: %s and %s", x.Enum().FullName(), v.Name(), w.Name())
					}
				}
			}
		}
	}
	for i := range six.Len() {
		m := six.Get(i)
		old := -1
		for j := range five.Len() {
			if name(five.Get(j)) == protocol5Methods[name(m)] {
				old = j
			}
		}
		if old < 0 {
			t.Fatalf("%s has no protocol 5 name", name(m))
		}
		compare(five.Get(old).Input(), m.Input())
		compare(five.Get(old).Output(), m.Output())
	}
	want := []string{"tfplugin6.Schema.Attribute 10", "tfplugin6.Schema.Attribute 11", "tfplugin6.Schema.Attribute 12"}
	if got := slices.Sorted(maps.Keys(differences)); !slices.Equal(got, want) {
		t.Errorf("fields with another encoding: %v, want %v", got, want)
	}
}

type flagSchema5 struct {
	tfplugin5.UnimplementedProviderServer
}

func (flagSchema5) GetSchema(context.Context, *tfplugin5.GetProviderSchema_Request) (*tfplugin5.GetProviderSchema_Response, error) {
	attributes := []*tfplugin5.Schema_Attribute{{Name: "plain", Type: []byte(`"string"`)}, {Name: "untyped"}}
	for i := range 128 {
		attributes = append(attributes, &tfplugin5.Schema_Attribute{
			Name: fmt.Sprint("flags", i), Type: []byte(`["list","bool"]`), Description: "text", DescriptionKind: tfplugin5.StringKind_MARKDOWN,
			Required: i&1 != 0, Optional: i&2 != 0, Computed: i&4 != 0, Sensitive: i&8 != 0, Deprecated: i&16 != 0,
			WriteOnly: i&32 != 0, DeprecationMessage: map[bool]string{true: "use another"}[i&64 != 0],
		})
	}
	nested := &tfplugin5.Schema_NestedBlock{TypeName: "rule", Nesting: tfplugin5.Schema_NestedBlock_SET, MinItems: 1, MaxItems: 3,
		Block: &tfplugin5.Schema_Block{Attributes: attributes}}
	schema := &tfplugin5.Schema{Version: 4, Block: &tfplugin5.Schema_Block{Attributes: attributes, BlockTypes: []*tfplugin5.Schema_NestedBlock{nested},
		Description: "block", Deprecated: true, DeprecationMessage: "gone"}}
	return &tfplugin5.GetProviderSchema_Response{Provider: schema, ProviderMeta: schema,
		ResourceSchemas: map[string]*tfplugin5.Schema{"example": schema}, DataSourceSchemas: map[string]*tfplugin5.Schema{"data": schema},
		Diagnostics: []*tfplugin5.Diagnostic{{Severity: tfplugin5.Diagnostic_WARNING, Summary: "old", Detail: "detail"}}}, nil
}

type flagSchema6 struct {
	tfplugin6.UnimplementedProviderServer
}

func (flagSchema6) GetProviderSchema(context.Context, *tfplugin6.GetProviderSchema_Request) (*tfplugin6.GetProviderSchema_Response, error) {
	attributes := []*tfplugin6.Schema_Attribute{{Name: "plain", Type: []byte(`"string"`)}, {Name: "untyped"}}
	for i := range 128 {
		attributes = append(attributes, &tfplugin6.Schema_Attribute{
			Name: fmt.Sprint("flags", i), Type: []byte(`["list","bool"]`), Description: "text", DescriptionKind: tfplugin6.StringKind_MARKDOWN,
			Required: i&1 != 0, Optional: i&2 != 0, Computed: i&4 != 0, Sensitive: i&8 != 0, Deprecated: i&16 != 0,
			WriteOnly: i&32 != 0, DeprecationMessage: map[bool]string{true: "use another"}[i&64 != 0],
		})
	}
	nested := &tfplugin6.Schema_NestedBlock{TypeName: "rule", Nesting: tfplugin6.Schema_NestedBlock_SET, MinItems: 1, MaxItems: 3,
		Block: &tfplugin6.Schema_Block{Attributes: attributes}}
	schema := &tfplugin6.Schema{Version: 4, Block: &tfplugin6.Schema_Block{Attributes: attributes, BlockTypes: []*tfplugin6.Schema_NestedBlock{nested},
		Description: "block", Deprecated: true, DeprecationMessage: "gone"}}
	return &tfplugin6.GetProviderSchema_Response{Provider: schema, ProviderMeta: schema,
		ResourceSchemas: map[string]*tfplugin6.Schema{"example": schema}, DataSourceSchemas: map[string]*tfplugin6.Schema{"data": schema},
		Diagnostics: []*tfplugin6.Diagnostic{{Severity: tfplugin6.Diagnostic_WARNING, Summary: "old", Detail: "detail"}}}, nil
}

func TestProtocolsGiveTheSameSchema(t *testing.T) {
	read := func(version int, register func(*grpc.Server)) GetProviderSchemaResponse {
		server := grpc.NewServer()
		register(server)
		conn := ServeBufConn(t, server, bufconn.Listen(1<<16))
		factory := VersionedPlugins[version][ProviderPluginName].(interface {
			GRPCClient(context.Context, *plugin.GRPCBroker, *grpc.ClientConn) (any, error)
		})
		client, err := factory.GRPCClient(t.Context(), nil, conn)
		if err != nil {
			t.Fatal(err)
		}
		schema := client.(*GRPCProvider).GetProviderSchema()
		schema.impliedTypes = nil
		return schema
	}
	five := read(5, func(s *grpc.Server) { tfplugin5.RegisterProviderServer(s, flagSchema5{}) })
	six := read(6, func(s *grpc.Server) { tfplugin6.RegisterProviderServer(s, flagSchema6{}) })
	if !reflect.DeepEqual(five, six) {
		t.Errorf("protocol 5 gives another schema than protocol 6")
	}
	writeOnly := 0
	for _, attribute := range five.ResourceTypes["example"].Block.BlockTypes["rule"].Attributes {
		if attribute.WriteOnly {
			writeOnly++
		}
	}
	if len(five.Diagnostics) != 1 || writeOnly != 64 {
		t.Errorf("%d diagnostics and %d write-only attributes, want 1 and 64", len(five.Diagnostics), writeOnly)
	}
}
