// SPDX-License-Identifier: Apache-2.0

package inventory

// NotSet records a successful read in which the service reported that an
// optional setting has no value, or that it cannot apply to this variant. It
// is ordinary comparison evidence: equal on both sides, drift against a value.
// It is not valid for any field in the catalog. A missing key still means that
// the reader did not record the field, and an empty value stays unknown.
const NotSet = "(not set)"

// SetOptional records value, or NotSet when the response itself establishes
// that there is none. Otherwise it leaves the field unrecorded. Never pass
// none for a failed read or merely because a response omitted the field.
func SetOptional(config map[string]string, field, value string, none bool) {
	switch {
	case value != "":
		config[field] = value
	case none:
		config[field] = NotSet
	}
}
