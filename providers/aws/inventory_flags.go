// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"

	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// sdkFlags counts the boolean and long members in a client's latest response.
// The SDK decodes some of them without a pointer, so an omitted one looks like
// false or zero even where the service default is different. Not safe for concurrent requests.
type sdkFlags struct {
	smithyhttp.ClientProtocol
	seen map[*smithy.Schema]int
}

func (f *sdkFlags) wrap(p smithyhttp.ClientProtocol) smithyhttp.ClientProtocol {
	f.ClientProtocol = p
	return f
}

func (f *sdkFlags) DeserializeResponse(ctx context.Context, op *smithy.OperationSchema, types *smithy.TypeRegistry, resp *smithyhttp.Response, out smithy.Deserializable) error {
	f.seen = map[*smithy.Schema]int{}
	return f.ClientProtocol.DeserializeResponse(ctx, op, types, resp, flagOutput{out, f.seen})
}

// known reports whether v came from the response. False counts only if all the
// objects that can hold the member included it.
func (f *sdkFlags) known(member *smithy.Schema, objects int, v bool) bool {
	return v || f.seen[member] == objects
}

func (f *sdkFlags) set(fields map[string]string, name string, member *smithy.Schema, objects int, v bool) {
	if f.known(member, objects, v) {
		dataBool(fields, name, &v)
	}
}

type flagOutput struct {
	smithy.Deserializable
	seen map[*smithy.Schema]int
}

func (o flagOutput) Deserialize(d smithy.ShapeDeserializer) error {
	return o.Deserializable.Deserialize(flagReader{d, o.seen})
}

type flagReader struct {
	smithy.ShapeDeserializer
	seen map[*smithy.Schema]int
}

func (r flagReader) ReadBool(member *smithy.Schema, v *bool) error {
	r.seen[member]++
	return r.ShapeDeserializer.ReadBool(member, v)
}

func (r flagReader) ReadInt64(member *smithy.Schema, v *int64) error {
	r.seen[member]++
	return r.ShapeDeserializer.ReadInt64(member, v)
}
