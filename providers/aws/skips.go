// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"log"
	"maps"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// A skipLedger holds what one service leaves out until its discovery ends. AWS
// can return an object on several pages, or in several lists, while its state
// changes. Only the whole discovery shows what the service imports.
type skipLedger struct {
	order []awsObject // of the first sighting
	left  map[awsObject]*leftOut
	found map[awsObject]string // import IDs of the objects that are not left out
}

type awsObject struct{ resourceType, name string }

type leftOut struct {
	id      string                // what an ID filter can name
	kept    []importreport.Reason // reasons that no change of state removes
	state   *stateSkip            // the last one
	leaving *stateSkip            // the last one that says that the object goes away
}

type stateSkip struct {
	reason  importreport.Reason
	refusal error // the answer to an ID filter that names the object
}

func (l *skipLedger) add(object awsObject, id string, reason importreport.Reason, refusal error) {
	left := l.left[object]
	if left == nil {
		left = &leftOut{}
		l.left[object] = left
		l.order = append(l.order, object)
	}
	left.id = id
	switch {
	case stateReason(reason):
		left.state = &stateSkip{reason, refusal}
		if reason == importreport.ReasonDeleted {
			left.leaving = left.state
		}
	case !slices.Contains(left.kept, reason):
		left.kept = append(left.kept, reason)
	}
}

// stateReason reports whether another sighting of the object can differ.
func stateReason(reason importreport.Reason) bool {
	return reason == importreport.ReasonNotReady || reason == importreport.ReasonDeleted
}

// settleSkips runs the discovery of a service and then counts each object that
// it left out once. An imported object was only not ready yet, unless a sighting
// says that it goes away. Such a report stays, in whatever order AWS returned the
// two: the import can be out of date. Reasons such as ownership always stay.
func (s *AWSService) settleSkips(discover func() error) error {
	ledger := &skipLedger{left: map[awsObject]*leftOut{}, found: map[awsObject]string{}}
	s.ledger = ledger
	err := discover()
	s.ledger = nil
	s.dropRepeated()
	if len(ledger.order) == 0 {
		return err
	}
	for i := range s.Resources {
		r := &s.Resources[i]
		ledger.found[awsObject{r.InstanceInfo.Type, r.InstanceState.ID}] = r.InstanceState.ID
	}
	var refusal error
	for _, object := range ledger.order {
		left := ledger.left[object]
		id, found := ledger.found[object]
		if !found {
			id = left.id
		}
		for _, reason := range left.kept {
			s.CountSkipped(reason, object.resourceType, id)
		}
		state := left.state
		if found {
			state = left.leaving
		}
		switch {
		case state == nil:
		case state.refusal != nil:
			if err != nil {
				log.Print(state.refusal) // the caller sees only the error
			} else if refusal == nil {
				refusal = state.refusal
			}
		case found || len(left.kept) == 0: // else the object counts already
			s.CountSkipped(state.reason, object.resourceType, id)
		}
	}
	if err != nil {
		return err
	}
	return refusal
}

// dropRepeated keeps one resource for an object that several pages returned.
// Some IDs are unique only below a parent, which is another attribute.
func (s *AWSService) dropRepeated() {
	type address struct{ resourceType, name, id string }
	seen := make(map[address]*tfcompat.InstanceState, len(s.Resources))
	s.Resources = slices.DeleteFunc(s.Resources, func(r terraformutils.Resource) bool {
		key := address{r.InstanceInfo.Type, r.ResourceName, r.InstanceState.ID}
		first, ok := seen[key]
		if !ok {
			seen[key] = r.InstanceState
			return false
		}
		return first.Meta["import_id"] == r.InstanceState.Meta["import_id"] && maps.Equal(first.Attributes, r.InstanceState.Attributes)
	})
}

// CountSkipped waits for the end of discovery, see settleSkips.
func (s *AWSService) CountSkipped(reason importreport.Reason, resourceType, id string) {
	s.countObject(reason, resourceType, id, id)
}

// countObject is CountSkipped for a list that does not have the import ID yet.
// The name must identify the object in every sighting. Without one, each
// sighting counts.
func (s *AWSService) countObject(reason importreport.Reason, resourceType, id, name string) {
	if s.ledger == nil || name == "" {
		s.Service.CountSkipped(reason, resourceType, id)
		return
	}
	s.ledger.add(awsObject{resourceType, name}, id, reason, nil)
}

// foundObject says that the object that countObject names is not left out.
func (s *AWSService) foundObject(resourceType, name, id string) {
	if s.ledger != nil {
		s.ledger.found[awsObject{resourceType, name}] = id
	}
}

// countForeign counts an object that EC2 shows to other accounts, too.
func (s *AWSService) countForeign(kind, id string) {
	s.countKept(importreport.ReasonOwnership, kind, id)
}

// countKept counts an object that discovery leaves out. An empty ID is no
// object. The type can have any prefix that a filter can have.
func (s *AWSService) countKept(reason importreport.Reason, kind, id string) {
	if id != "" {
		s.CountSkipped(reason, "aws_"+normalizeAWSFilterServiceName(kind), id)
	}
}
