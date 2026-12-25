// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"io"
)

// JSON streams a newline-terminated graph without buffering the entire report.
// Preserve the original encoding/json wire format, including sorted coverage keys.
func (r Report) JSON(out io.Writer) error {
	enc := jsontext.NewEncoder(graphWriter{out}, json.DefaultOptionsV1())
	return jsonv2.MarshalEncode(enc, r)
}

type graphWriter struct{ io.Writer }

func (w graphWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}
