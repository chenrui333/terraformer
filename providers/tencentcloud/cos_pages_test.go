// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/tencentyun/cos-go-sdk-v5"
)

func TestListCosBucketsReadsEveryPage(t *testing.T) {
	const page = `<ListAllMyBucketsResult><Buckets><Bucket><Name>%s</Name></Bucket></Buckets>%s</ListAllMyBucketsResult>`
	const more = `<IsTruncated>true</IsTruncated><NextMarker>second</NextMarker>`
	for last, wantErr := range map[string]bool{"": false, more: true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/xml")
			if r.URL.Query().Get("marker") == "" {
				_, _ = fmt.Fprintf(w, page, "a", more)
				return
			}
			_, _ = io.WriteString(w, fmt.Sprintf(page, "b", last))
		}))
		u, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		buckets, err := listCosBuckets(t.Context(), cos.NewClient(&cos.BaseURL{ServiceURL: u}, server.Client()))
		server.Close()
		if (err != nil) != wantErr || (err == nil && (len(buckets) != 2 || buckets[0].Name != "a" || buckets[1].Name != "b")) {
			t.Errorf("last page %q: got %v and error %v, want error %t", last, buckets, err, wantErr)
		}
	}
}
