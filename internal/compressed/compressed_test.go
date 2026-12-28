// SPDX-License-Identifier: Apache-2.0

package compressed

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// A binary must use what the reviewed files say.
func TestCopiesAreCurrent(t *testing.T) {
	for _, file := range []string{"internal/credentials/sensitive.json", "terraformutils/argument_defaults.json"} {
		reviewed, err := os.ReadFile("../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		var want, got map[string]any
		if err := json.Unmarshal(reviewed, &want); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile("../../" + file + ".gz")
		if err == nil {
			err = Decode(data, &got)
		}
		if err != nil || len(want) == 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("%v; run: gzip -9nkf %s", err, file)
		}
	}
}
