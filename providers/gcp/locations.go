// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"errors"
	"regexp"

	"google.golang.org/api/compute/v1"
)

// Compute regions look like us-central1 or northamerica-northeast2. Global,
// multi-region and dual-region locations (us, europe, nam4) do not.
var computeRegion = regexp.MustCompile(`^[a-z]+(-[a-z]+)+[0-9]+$`)

// A regional pass owns its region. The global pass owns every location that
// no --regions value can select, so nothing is imported twice or left out.
func (s *GCPService) locations(list func(visit func(id string)) error) ([]string, error) {
	if region := s.GetArgs()["region"].(compute.Region).Name; region != "" {
		return []string{region}, nil
	}
	var locations []string
	err := list(func(id string) {
		if !computeRegion.MatchString(id) {
			locations = append(locations, id)
		}
	})
	return locations, err
}

// pageTokens stops a list whose server repeats a continuation token.
type pageTokens map[string]bool

func (p pageTokens) next(token string) error {
	if token != "" && p[token] {
		return errors.New("repeated page token")
	}
	p[token] = true
	return nil
}

// A label can have an empty value, which conversion otherwise drops.
var labelValues = []string{"labels."}
