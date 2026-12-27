// SPDX-License-Identifier: Apache-2.0

package heroku

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/chenrui333/terraformer/terraformutils"
	heroku "github.com/heroku/heroku-go/v6"
)

type HerokuService struct { //nolint
	terraformutils.Service
}

func (s *HerokuService) generateService() *heroku.Service {
	// Keep credentials local to this import. SDK debug dumps entire response
	// bodies, including error details that Terraformer withholds from logs.
	return heroku.NewService(&http.Client{Transport: nextRangeTransport{&heroku.Transport{
		Password:  s.Args["api_key"].(string),
		Transport: http.DefaultTransport,
	}}})
}

// nextRangeTransport returns whole lists. Heroku truncates a long one and names
// the rest in a Next-Range header, which the SDK ignores. It must wrap
// the SDK transport, which turns a refused page into a heroku.Error.
type nextRangeTransport struct {
	*heroku.Transport
}

func (t nextRangeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.Transport.RoundTrip(req)
	if err != nil || resp.Header.Get("Next-Range") == "" {
		return resp, err
	}
	var items []json.RawMessage
	seen := map[string]bool{}
	for {
		var page []json.RawMessage
		err := json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("heroku: reading a partial list: %w", err)
		}
		items = append(items, page...)

		next := resp.Header.Get("Next-Range")
		if next == "" {
			break
		}
		if seen[next] {
			return nil, errors.New("heroku: incomplete list: repeated Next-Range")
		}
		seen[next] = true
		req = req.Clone(req.Context())
		req.Header.Set("Range", next)
		if resp, err = t.Transport.RoundTrip(req); err != nil {
			return nil, err
		}
	}
	body, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}
