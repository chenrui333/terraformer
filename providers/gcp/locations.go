// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"errors"
	"strings"

	"google.golang.org/api/compute/v1"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Compute regions look like us-central1 or northamerica-northeast2. Global,
// multi-region and dual-region locations (us, europe, nam4) do not.
var computeRegion = lazyregexp.New(`^[a-z]+(-[a-z]+)+[0-9]+$`)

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

// locationID splits an exact ID that belongs to this pass. IDs of another
// project or region are left to the pass that selects it.
func (s *GCPService) locationID(root, collection, id string) (location, name string, ok bool) {
	rest, ok := strings.CutPrefix(id, root+"/locations/")
	if !ok {
		return "", "", false
	}
	location, name, ok = strings.Cut(rest, "/"+collection+"/")
	region := s.GetArgs()["region"].(compute.Region).Name
	return location, name, ok && resourceSegment(location) && resourceSegment(name) &&
		(location == region || (region == "" && !computeRegion.MatchString(location)))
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

// unreachable fails a successful response that leaves out some locations.
// Omitting their objects would look like a complete inventory without them.
func unreachable(service string, locations []string) error {
	if len(locations) == 0 {
		return nil
	}
	return importreport.Guidance(service + " did not return every location; retry the import later")
}

// A label can have an empty value, which conversion otherwise drops.
var labelValues = []string{"labels."}
