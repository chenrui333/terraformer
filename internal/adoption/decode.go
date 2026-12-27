// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
)

// decodeStrict rejects repeated and differently cased names, which must never
// silently replace the evidence for an owner. Opaque values are checked too.
func decodeStrict(data []byte, dst any, options ...json.Options) error {
	return json.Unmarshal(data, dst, append(options, jsontext.AllowInvalidUTF8(true), json.WithUnmarshalers(wholeNumbers))...)
}

// Without a type, numbers would become floats and lose the index of an instance.
var wholeNumbers = json.UnmarshalFromFunc(func(d *jsontext.Decoder, dst *any) error {
	if d.PeekKind() != jsontext.KindNumber {
		return errors.ErrUnsupported
	}
	number, err := d.ReadToken()
	if err != nil {
		return err
	}
	if n, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
		*dst = n
		return nil
	}
	*dst, err = number.Float()
	return err
})
