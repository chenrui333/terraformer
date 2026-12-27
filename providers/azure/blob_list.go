// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// blobClient lists the blobs of one storage account. The SDK for Blob storage
// can also read lists in Apache Arrow format, and adds 2.5 MiB to each binary
// for it.
type blobClient struct {
	endpoint string
	client   *azcore.Client
}

type blobItem struct {
	Name          string
	Type          string
	ContentLength *int64
}

func newBlobClient(endpoint string, credential azcore.TokenCredential, options policy.ClientOptions) (*blobClient, error) {
	client, err := azcore.NewClient("github.com/chenrui333/terraformer/providers/azure", "v1.0.0", runtime.PipelineOptions{
		PerRetry: []policy.Policy{runtime.NewBearerTokenPolicy(credential, []string{"https://storage.azure.com/.default"}, nil)},
	}, &options)
	if err != nil {
		return nil, err
	}
	return &blobClient{endpoint, client}, nil
}

// blobName is query-escaped if XML cannot represent it.
type blobName struct {
	Encoded bool   `xml:"Encoded,attr"`
	Text    string `xml:",chardata"`
}

type blobPage struct {
	XMLName xml.Name `xml:"EnumerationResults"`
	Blobs   []struct {
		Name       blobName `xml:"Name"`
		Properties struct {
			BlobType      string `xml:"BlobType"`
			ContentLength *int64 `xml:"Content-Length"`
		} `xml:"Properties"`
	} `xml:"Blobs>Blob"`
	NextMarker string `xml:"NextMarker"`
}

// list visits blobs whose name starts with prefix until visit returns false.
// Snapshots, deleted blobs and earlier versions are not listed by default.
func (c *blobClient) list(ctx context.Context, container, prefix string, visit func(blobItem) (bool, error)) error {
	seen := map[string]bool{}
	for marker := ""; ; {
		page, err := c.page(ctx, container, prefix, marker)
		if err != nil {
			return err
		}
		for _, blob := range page.Blobs {
			item := blobItem{Name: blob.Name.Text, Type: blob.Properties.BlobType, ContentLength: blob.Properties.ContentLength}
			if blob.Name.Encoded {
				if item.Name, err = url.QueryUnescape(blob.Name.Text); err != nil {
					return err
				}
			}
			if more, err := visit(item); err != nil || !more {
				return err
			}
		}
		if marker = page.NextMarker; marker == "" {
			return nil
		}
		if seen[marker] {
			return errors.New("repeated blob continuation marker")
		}
		seen[marker] = true
	}
}

func (c *blobClient) page(ctx context.Context, container, prefix, marker string) (*blobPage, error) {
	req, err := runtime.NewRequest(ctx, http.MethodGet, runtime.JoinPaths(c.endpoint, container))
	if err != nil {
		return nil, err
	}
	query := url.Values{"restype": {"container"}, "comp": {"list"}}
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if marker != "" {
		query.Set("marker", marker)
	}
	req.Raw().URL.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")
	req.Raw().Header.Set("Accept", "application/xml")
	req.Raw().Header["x-ms-version"] = []string{"2026-12-06"}
	resp, err := c.client.Pipeline().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return nil, runtime.NewResponseError(resp)
	}
	page := &blobPage{}
	return page, runtime.UnmarshalAsXML(resp, page)
}
