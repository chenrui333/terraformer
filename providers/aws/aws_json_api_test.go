// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/chenrui333/terraformer/terraformutils"
)

// awsJSONConfig serves AWS JSON operations from respond, which returns either
// a response object or the error code of a client error.
func awsJSONConfig(t *testing.T, respond func(operation string, request map[string]any) (any, string)) aws.Config {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, operation, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
		request := map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("%s: %v", operation, err)
		}
		response, code := respond(operation, request)
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		if code != "" {
			if response == nil {
				response = map[string]any{"__type": code, "message": "fixture"}
			}
			w.WriteHeader(http.StatusBadRequest)
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	t.Cleanup(server.Close)
	return aws.Config{
		Region:           "us-east-1",
		Credentials:      credentials.NewStaticCredentialsProvider("test", "test", ""),
		HTTPClient:       server.Client(),
		RetryMaxAttempts: 1,
		BaseEndpoint:     aws.String(server.URL),
	}
}

func awsResourceIDs(resources []terraformutils.Resource, resourceType string) []string {
	var ids []string
	for _, r := range resources {
		if r.InstanceInfo.Type == resourceType {
			ids = append(ids, r.InstanceState.ID)
		}
	}
	slices.Sort(ids)
	return ids
}
