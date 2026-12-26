// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestSkipResource(t *testing.T) {
	for _, tc := range []struct {
		filters         []string
		refused, logged bool
	}{
		{nil, false, true},
		{[]string{"image=other"}, false, false},
		{[]string{"image=other:public"}, true, false},
		{[]string{"Name=id;Value=public"}, true, false},
		{[]string{"image=public", "image=other"}, false, false},
		{[]string{"volume=public"}, false, true},
		{[]string{"Type=image;Name=label;Value=public"}, false, true},
	} {
		t.Run(strings.Join(tc.filters, " "), func(t *testing.T) {
			s := Service{ProviderName: "example"}
			if err := s.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&output)
			err := s.SkipResource("example_image", "public", "someone else owns it")
			// The command line prints only guidance about a failed discovery.
			if shown := err != nil && strings.Contains(importreport.ProviderFailure("discovery", err).Error(), `cannot import example_image "public"`); shown != tc.refused || err != nil != tc.refused {
				t.Errorf("error = %v, want refusal %t", err, tc.refused)
			}
			if logged := strings.Contains(output.String(), `Skipping example_image "public"`); logged != tc.logged {
				t.Errorf("log = %q, want a message %t", output.String(), tc.logged)
			}
		})
	}
}
