// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
)

// A batch read succeeds even when AWS leaves some of the objects out.
func TestUnprocessedObjectsStopDiscovery(t *testing.T) {
	config, err := discoveryService(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch path := r.URL.Path; {
		case path == "/named-queries":
			body = `{"NamedQueryIds":["a","b"]}`
		case path == "/batch-get-named-queries":
			body = `{"NamedQueries":[{"NamedQueryId":"a","Name":"a","Database":"d","QueryString":"SELECT 1"}],` +
				`"UnprocessedNamedQueryIds":[{"NamedQueryId":"b","ErrorCode":"INTERNAL_FAILURE"}]}`
		case strings.HasSuffix(path, "/member/get"):
			body = `{"members":[],"unprocessedAccounts":[{"accountId":"111111111111","result":"internal error"}]}`
		default:
			t.Errorf("unexpected request: %s", path)
		}
		response, err := discoveryXML(http.StatusOK, body)
		response.Header.Set("Content-Type", "application/json")
		return response, err
	}).loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	g := &AthenaGenerator{}
	err = g.loadNamedQueries((*athenaSDKReader)(athena.NewFromConfig(config)), []string{"primary"})
	if err == nil || !strings.Contains(err.Error(), "1 of its named queries") {
		t.Errorf("an unprocessed named query returned %v", err)
	}
	_, err = getGuardDutyMember((*guarddutySDKReader)(guardduty.NewFromConfig(config)), "detector", "111111111111")
	if err == nil || !strings.Contains(err.Error(), "111111111111") {
		t.Errorf("an unprocessed member account returned %v", err)
	}
}
