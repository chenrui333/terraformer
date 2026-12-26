// SPDX-License-Identifier: Apache-2.0

package pagerduty

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// eventRuleTransport returns whole event rule lists. The SDK reads one page of
// them: it has no offset for ruleset rules, and sends the one for service rules
// under a name that the API does not know.
type eventRuleTransport struct{}

func (eventRuleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/rules") {
		return resp, err
	}
	var list struct {
		Rules []json.RawMessage `json:"rules"`
	}
	for offset := 0; ; {
		// The SDK explains a refusal and repeats a request that was throttled.
		if resp.StatusCode != http.StatusOK {
			return resp, nil
		}
		var page struct {
			Rules  []json.RawMessage `json:"rules"`
			Offset int               `json:"offset"`
			Limit  int               `json:"limit"`
			More   bool              `json:"more"`
		}
		err := json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("pagerduty: reading event rules: %w", err)
		}
		list.Rules = append(list.Rules, page.Rules...)
		if !page.More {
			break
		}
		if page.Offset != offset || page.Limit <= 0 {
			return nil, errors.New("pagerduty: incomplete event rules: the offset did not advance")
		}
		offset += page.Limit
		req = req.Clone(req.Context())
		query := req.URL.Query()
		query.Set("offset", strconv.Itoa(offset))
		req.URL.RawQuery = query.Encode()
		if resp, err = http.DefaultTransport.RoundTrip(req); err != nil {
			return nil, err
		}
	}
	body, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}
