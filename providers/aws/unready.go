// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// countUnready reports an object that discovery leaves out because of its
// state. ready must be true for objects left out for any other reason.
func (s *AWSService) countUnready(ready bool, resourceType, id string, reason importreport.Reason) {
	if !ready {
		s.countKept(reason, resourceType, id)
	}
}

// countStillUnready is countUnready for the objects of a complete list, by ID. A
// list can show an object on two pages while its state changes, so objects that
// are imported do not count.
func (s *AWSService) countStillUnready(resourceType string, unready map[string]importreport.Reason) {
	for i := range s.Resources {
		if r := &s.Resources[i]; r.InstanceInfo.Type == resourceType {
			delete(unready, r.InstanceState.ID)
		}
	}
	for id, reason := range unready {
		s.countUnready(false, resourceType, id, reason)
	}
}

// awsStateReason separates objects that are going away, which is expected,
// from those that a later import can still find. A failed deletion leaves the
// object in place, but a released one is gone even after a failure.
func awsStateReason(state string) importreport.Reason {
	state = strings.ToLower(state)
	contains := func(part string) bool { return strings.Contains(state, part) }
	if strings.HasPrefix(state, "released") || !contains("fail") && slices.ContainsFunc([]string{
		"delet", "terminat", "disassociat", "dissociat", "detach", "deprovision",
		"draining", "inactive", "expired", "cancel", "reject", "resigned", "removed",
	}, contains) {
		return importreport.ReasonDeleted
	}
	return importreport.ReasonNotReady
}
