// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

type blobReply func(*http.Request) (int, string)

func (f blobReply) Do(req *http.Request) (*http.Response, error) {
	status, body := f(req)
	return &http.Response{Request: req, StatusCode: status, Header: http.Header{"X-Ms-Error-Code": {"AuthorizationPermissionMismatch"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestBlobList(t *testing.T) {
	const blob = `<Blob><Name%s>%s</Name><Properties><Content-Length>512</Content-Length><Content-MD5 /><BlobType>%s</BlobType></Properties><OrMetadata /></Blob>`
	page := func(marker string, blobs ...string) string {
		return "\ufeff<?xml version=\"1.0\" encoding=\"utf-8\"?><EnumerationResults ServiceEndpoint=\"https://demo\" ContainerName=\"docs\"><Prefix>a b+c</Prefix><Blobs>" +
			strings.Join(blobs, "") + "</Blobs><NextMarker>" + marker + "</NextMarker></EnumerationResults>"
	}
	first := page("m/1 +", fmt.Sprintf(blob, "", "a b+c&amp;é", "BlockBlob"), fmt.Sprintf(blob, ` Encoded="true"`, "x%EF%BF%BE+y", "PageBlob"))
	var urls []string
	reply := func(req *http.Request) (int, string) {
		urls = append(urls, req.URL.String())
		if req.Header.Get("Authorization") != "Bearer test" || req.Header.Get("x-ms-version") == "" {
			t.Errorf("unexpected headers %v", req.Header)
		}
		if req.URL.Query().Get("marker") == "" {
			return http.StatusOK, first
		}
		return http.StatusOK, page("", fmt.Sprintf(blob, "", "last", "AppendBlob"))
	}
	list := func(reply blobReply, stop int) ([]string, error) {
		options := policy.ClientOptions{Transport: reply, Retry: policy.RetryOptions{MaxRetries: -1}}
		client, err := newBlobClient("https://demo.blob.core.windows.net", &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}}, options)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		err = client.list(t.Context(), "$root", "a b+c", func(item blobItem) (bool, error) {
			got = append(got, fmt.Sprintf("%s %q %d", item.Type, item.Name, *item.ContentLength))
			return len(got) != stop, nil
		})
		return got, err
	}
	got, err := list(reply, 0)
	if want := []string{`BlockBlob "a b+c&é" 512`, `PageBlob "x\ufffe y" 512`, `AppendBlob "last" 512`}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q and %v, want %q", got, err, want)
	}
	const base = "https://demo.blob.core.windows.net/$root?comp=list"
	if want := []string{base + "&prefix=a%20b%2Bc&restype=container", base + "&marker=m%2F1%20%2B&prefix=a%20b%2Bc&restype=container"}; !slices.Equal(urls, want) {
		t.Errorf("got requests %q, want %q", urls, want)
	}
	if got, err := list(reply, 1); err != nil || len(got) != 1 {
		t.Errorf("got %q and %v after the first blob", got, err)
	}
	if _, err := list(func(*http.Request) (int, string) { return http.StatusOK, first }, 0); err == nil || !strings.Contains(err.Error(), "repeated") {
		t.Errorf("followed a repeated marker: %v", err)
	}
	if _, err := list(func(*http.Request) (int, string) { return http.StatusOK, "<html>" }, 0); err == nil {
		t.Error("accepted a page that is not a blob list")
	}
	if _, err := list(func(*http.Request) (int, string) { return http.StatusOK, "" }, 0); err == nil {
		t.Error("accepted an empty response as an empty container")
	}
	_, err = list(func(*http.Request) (int, string) { return http.StatusForbidden, "<Error/>" }, 0)
	if failure, ok := errors.AsType[*azcore.ResponseError](err); !ok || failure.StatusCode != http.StatusForbidden || failure.ErrorCode != "AuthorizationPermissionMismatch" {
		t.Errorf("got %v for a refused list", err)
	}
}

type challengeTransport func(*http.Request) *http.Response

func (f challengeTransport) Do(req *http.Request) (*http.Response, error) { return f(req), nil }

type scopeCredential struct{ scopes []string }

func (c *scopeCredential) GetToken(_ context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
	c.scopes = append(c.scopes, options.Scopes...)
	return azcore.AccessToken{Token: options.Scopes[0], ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// A refused request is sent once more, with a token for the resource that the
// service names.
func TestBlobChallenge(t *testing.T) {
	const empty = "<EnumerationResults><Blobs /><NextMarker /></EnumerationResults>"
	const login = "Bearer authorization_uri=https://login.microsoftonline.com/tenant/oauth2/authorize"
	const usual = "https://storage.azure.com/.default"
	for name, tc := range map[string]struct {
		challenge string
		accepted  string // Token of the request that succeeds.
		requests  int
		scopes    []string
	}{
		"same resource":  {login + " resource_id=https://storage.azure.com", "", 2, []string{usual, usual}},
		"other resource": {login + `, resource_id="https://custom.example"`, "https://custom.example/.default", 2, []string{usual, "https://custom.example/.default"}},
		"still refused":  {login + " resource_id=https://storage.azure.com", "none", 2, []string{usual, usual}},
		"no resource":    {login, "none", 1, []string{usual}},
		"no challenge":   {"", "none", 1, []string{usual}},
	} {
		requests := 0
		credential := &scopeCredential{}
		client, err := newBlobClient("https://demo.blob.core.windows.net", credential, policy.ClientOptions{Retry: policy.RetryOptions{MaxRetries: -1}, Transport: challengeTransport(func(req *http.Request) *http.Response {
			requests++
			resp := &http.Response{Request: req, StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<Error/>"))}
			if token := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "); requests > 1 && (tc.accepted == "" || token == tc.accepted) {
				resp.StatusCode, resp.Body = http.StatusOK, io.NopCloser(strings.NewReader(empty))
			} else if tc.challenge != "" {
				resp.Header.Set("WWW-Authenticate", tc.challenge)
			}
			return resp
		})})
		if err != nil {
			t.Fatal(err)
		}
		err = client.list(t.Context(), "docs", "", func(blobItem) (bool, error) { return true, nil })
		failure, refused := errors.AsType[*azcore.ResponseError](err)
		if tc.accepted == "none" {
			if !refused || failure.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s: got %v, want the refusal", name, err)
			}
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if requests != tc.requests || !slices.Equal(credential.scopes, tc.scopes) {
			t.Errorf("%s: %d requests with tokens for %v", name, requests, credential.scopes)
		}
	}
}
