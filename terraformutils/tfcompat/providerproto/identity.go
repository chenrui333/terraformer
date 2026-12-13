// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"errors"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type identitySchema struct {
	version uint64
	typ     cty.Type
}

// Protocols 5 and 6 expose the same identity contract with distinct protobuf
// types. Load it once with the resource schemas; older plugins omit this RPC.
func setIdentitySchemas[A interface {
	GetName() string
	GetType() []byte
}, S interface {
	GetVersion() int64
	GetIdentityAttributes() []A
}](resp *GetProviderSchemaResponse, schemas map[string]S, diags Diagnostics, err error) bool {
	if status.Code(err) == codes.Unimplemented {
		return true
	}
	if err != nil {
		resp.Diagnostics = append(resp.Diagnostics, diagnosticsFromError(err)...)
		return false
	}
	resp.Diagnostics = append(resp.Diagnostics, diags...)
	if len(schemas) == 0 || diags.HasErrors() {
		return true
	}
	resp.identities = make(map[string]identitySchema, len(schemas))
	for name, schema := range schemas {
		version := schema.GetVersion()
		attrs := schema.GetIdentityAttributes()
		if version < 0 || len(attrs) == 0 {
			resp.Diagnostics = append(resp.Diagnostics, diagnosticsFromError(fmt.Errorf("invalid identity schema for %q", name))...)
			continue
		}
		types := make(map[string]cty.Type, len(attrs))
		for _, attr := range attrs {
			key := attr.GetName()
			if _, exists := types[key]; exists || key == "" {
				resp.Diagnostics = append(resp.Diagnostics, diagnosticsFromError(fmt.Errorf("invalid identity attribute for %q", name))...)
				continue
			}
			types[key] = resp.attributeType(key, attr.GetType())
		}
		resp.identities[name] = identitySchema{version: uint64(version), typ: cty.Object(types)}
	}
	return true
}

func decodeIdentity[T any, D interface {
	GetMsgpack() []byte
	GetJson() []byte
}, I interface {
	*T
	GetIdentityData() D
}](schema GetProviderSchemaResponse, name string, identity I, decode func(D, cty.Type) (cty.Value, error)) (*tfcompat.ResourceIdentity, error) {
	// Only an omitted envelope means no identity. The protobuf getters alone
	// cannot distinguish it from an envelope with no encoded value.
	if identity == nil {
		return nil, nil
	}
	data := identity.GetIdentityData()
	if len(data.GetMsgpack()) == 0 && len(data.GetJson()) == 0 {
		return nil, errors.New("invalid resource identity: missing payload")
	}
	id, ok := schema.identities[name]
	if !ok {
		return nil, fmt.Errorf("missing identity schema for %q", name)
	}
	value, err := decode(data, id.typ)
	if err != nil || !value.IsWhollyKnown() {
		// A decoder error can quote the provider's payload.
		return nil, errors.New("invalid resource identity")
	}
	if value.IsNull() {
		return nil, nil
	}
	return &tfcompat.ResourceIdentity{Version: id.version, Data: ctyjson.SimpleJSONValue{Value: value}}, nil
}

func (s GetProviderSchemaResponse) marshalIdentity(name string, identity *tfcompat.ResourceIdentity) ([]byte, error) {
	id, ok := s.identities[name]
	if !ok || id.version != identity.Version {
		return nil, fmt.Errorf("incompatible identity schema for %q", name)
	}
	data, err := msgpack.Marshal(identity.Data.Value, id.typ)
	if err != nil {
		return nil, errors.New("invalid current resource identity")
	}
	return data, nil
}
