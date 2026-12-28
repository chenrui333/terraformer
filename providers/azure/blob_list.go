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
	"github.com/chenrui333/terraformer/internal/lazyregexp"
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

var challengeResource = lazyregexp.New(`\bresource_id="?([^\s",]+)`)

func newBlobClient(endpoint string, credential azcore.TokenCredential, options policy.ClientOptions) (*blobClient, error) {
	scopes := []string{"https://storage.azure.com/.default"}
	authorization := &policy.BearerTokenOptions{AuthorizationHandler: policy.AuthorizationHandler{
		OnRequest: func(_ *policy.Request, authorize func(policy.TokenRequestOptions) error) error {
			return authorize(policy.TokenRequestOptions{Scopes: scopes})
		},
		// Like the SDK, send a refused request once more with a token for the
		// resource that the service names, and keep that for later requests.
		OnChallenge: func(_ *policy.Request, resp *http.Response, authorize func(policy.TokenRequestOptions) error) error {
			resource := challengeResource.FindStringSubmatch(resp.Header.Get("WWW-Authenticate"))
			if resource == nil {
				return runtime.NewResponseError(resp)
			}
			scopes = []string{strings.TrimSuffix(resource[1], "/.default") + "/.default"}
			return authorize(policy.TokenRequestOptions{Scopes: scopes})
		},
	}}
	client, err := azcore.NewClient("github.com/chenrui333/terraformer/providers/azure", "v1.0.0", runtime.PipelineOptions{
		PerRetry: []policy.Policy{runtime.NewBearerTokenPolicy(credential, scopes, authorization)},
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
	req.Raw().Header.Set("x-ms-version", "2026-12-06")
	resp, err := c.client.Pipeline().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return nil, runtime.NewResponseError(resp)
	}
	page := &blobPage{}
	if err := runtime.UnmarshalAsXML(resp, page); err != nil {
		return nil, err
	}
	if page.XMLName.Local == "" { // An empty body is not an error above.
		return nil, errors.New("empty blob list response")
	}
	return page, nil
}
