// SPDX-License-Identifier: Apache-2.0

// Package compressed reads embedded tables. Each has a JSON file for review
// next to it. Only the compressed copy is part of a binary.
package compressed

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
)

// Decode reads a table into target.
func Decode(data []byte, target any) error {
	file, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	return json.NewDecoder(file).Decode(target)
}
