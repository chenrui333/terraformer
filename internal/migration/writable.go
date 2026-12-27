// SPDX-License-Identifier: Apache-2.0

package migration

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
)

var errUnwritable = errors.New("cannot serialize private review")

// IndexWritable is IndexReview for a report that will be written as the next
// previous review. It fails if ReadPrevious would not accept the written report.
//
// The report is encoded in full, but only to learn that it can be and how long
// it is. Decoding it again would only rebuild the same report, so the decoder's
// own checks apply to the original. TestIndexWritable pins both properties.
func IndexWritable(r Report) (PrivateReview, error) {
	var size byteCount
	// The decoder would see replacements for invalid UTF-8, not the original.
	enc := jsontext.NewEncoder(&size, jsonv1.DefaultOptionsV1(), jsontext.AllowInvalidUTF8(false))
	if err := json.MarshalEncode(enc, r); err != nil {
		return PrivateReview{}, errUnwritable
	}
	if size > privateReviewLimit {
		return PrivateReview{}, errTooLarge
	}
	for depth, side := 0, &r; side != nil; depth, side = depth+1, side.Destination {
		if depth > 1 || !side.decodable() {
			return PrivateReview{}, errInvalidAssessment
		}
	}
	current, err := IndexReview(r)
	if err == nil && !r.agrees() {
		return PrivateReview{}, errInconsistent
	}
	return current, err
}

// byteCount measures an encoded report without keeping it.
type byteCount int64

func (n *byteCount) Write(p []byte) (int, error) {
	*n += byteCount(len(p))
	return len(p), nil
}

// decodable repeats what reviewDecoder and nodeDecoder require of one side.
func (r *Report) decodable() bool {
	switch r.ExitCode {
	case 0, 2, 3, 5, 6:
	default:
		return false
	}
	return r.Edges != nil && r.Changes != nil && (len(r.Impact) == 0 || r.Impact[0] >= 1) &&
		!slices.ContainsFunc(r.Nodes, func(n Node) bool { return n.States == nil || n.Reasons == nil || n.Item == 0 && n.Type != "" })
}
