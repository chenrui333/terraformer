// SPDX-License-Identifier: Apache-2.0

// Package statefile reads Terraform state without keeping it in memory.
package statefile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// An Index has what Walk finds outside of the resources.
type Index struct {
	Expected int // A size hint for Outputs.
	Version  int
	// Resources reports a list of resources, which can be empty.
	Resources bool
	Outputs   map[string]struct{}
}

// Walk streams the resources array for both staged validation and prior-state
// metadata checks. A Decoder.Decode of the outer object buffers all of it.
func Walk(ctx context.Context, src io.Reader, index *Index, resource func(*json.Decoder) error) error {
	dec := json.NewDecoder(src)
	invalid := errors.New("invalid generated Terraform state")
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	var seenResources, seenOutputs, seenVersion bool
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return invalid
		}
		switch {
		case strings.EqualFold(key, "resources"):
			if seenResources {
				return invalid
			}
			seenResources = true
			if index != nil {
				index.Resources = true
			}
			if token, err := dec.Token(); err != nil || token != json.Delim('[') {
				return invalid
			}
			for dec.More() {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := resource(dec); err != nil {
					return err
				}
			}
			if token, err := dec.Token(); err != nil || token != json.Delim(']') {
				return invalid
			}
		case strings.EqualFold(key, "outputs"):
			if seenOutputs {
				return invalid
			}
			seenOutputs = true
			if walkOutputs(dec, index) != nil {
				return invalid
			}
		case strings.EqualFold(key, "version"):
			var version int
			if seenVersion || dec.Decode(&version) != nil {
				return invalid
			}
			seenVersion = true
			if index != nil {
				index.Version = version
			}
		default:
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return invalid
			}
		}
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return invalid
	}
	return ctx.Err()
}

// Read outputs one by one too. There is about one for each resource, and the
// decoder would keep a buffer for all of them until the end of the file.
func walkOutputs(dec *json.Decoder, index *Index) error {
	token, err := dec.Token()
	if err != nil || token == nil { // null
		return err
	}
	if token != json.Delim('{') {
		return errors.New("expected an object")
	}
	var value any = new(json.RawMessage) // Not inspected in a prior state.
	if index != nil {
		index.Outputs = make(map[string]struct{}, index.Expected)
		value = new(struct{})
	}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		if err := dec.Decode(value); err != nil {
			return err
		}
		if index != nil {
			index.Outputs[token.(string)] = struct{}{} // Object keys are always strings.
		}
	}
	_, err = dec.Token() // }
	return err
}
