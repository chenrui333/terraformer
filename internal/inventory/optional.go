// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"strconv"
	"strings"
)

// NotSet records a successful read in which the service reported that an
// optional setting has no value, or that it cannot apply to this variant. It
// is ordinary comparison evidence: equal on both sides, drift against a value.
// It is not valid for any field in the catalog. A missing key still means that
// the reader did not record the field, and an empty value stays unknown.
const NotSet = "(not set)"

// SetOptional records value, or NotSet when the response itself establishes
// that there is none. Otherwise it leaves the field unrecorded. Never pass
// none for a failed read or merely because a response omitted the field.
//
// Some values are free text, such as the key of an S3 error page. One that
// reads like NotSet, or like a quoted value, is quoted to stay distinct.
func SetOptional(config map[string]string, field, value string, none bool) {
	switch {
	case value == NotSet || strings.HasPrefix(value, `"`):
		config[field] = strconv.Quote(value)
	case value != "":
		config[field] = value
	case none:
		config[field] = NotSet
	}
}
