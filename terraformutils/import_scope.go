// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"
)

// ImportScopeDigest binds an ordered tuple of public selectors captured by the
// initialized adapter. Never pass credentials, principal names or raw config.
// Label optional components (e.g. "namespace=") to distinguish an intentional
// default from a missing required selector.
func ImportScopeDigest(ctx context.Context, provider string, selectors ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if provider == "" || len(selectors) == 0 {
		return "", errors.New("missing import scope")
	}
	for _, value := range selectors {
		if value == "" || !utf8.ValidString(value) || strings.TrimSpace(value) != value || strings.ContainsAny(value, "@?#\r\n\x00") {
			return "", errors.New("expected public import selectors without credentials, queries or fragments")
		}
		if strings.Contains(value, "://") {
			u, err := url.Parse(value)
			if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
				return "", errors.New("invalid public import endpoint")
			}
		}
	}
	data, err := json.Marshal([]any{provider, selectors})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}
