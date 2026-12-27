// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// countState counts an object that its state keeps out of the import. An empty
// ID is no object.
func (s *AWSService) countState(kind, id, state string) {
	reason := importreport.ReasonNotReady
	switch state = strings.ToLower(state); {
	case strings.Contains(state, "fail"):
	case strings.Contains(state, "delet"), strings.Contains(state, "terminat"), strings.Contains(state, "disassociat"):
		reason = importreport.ReasonDeleted
	}
	s.countKept(reason, kind, id)
}

// countForeign counts an object that EC2 shows to other accounts, too.
func (s *AWSService) countForeign(kind, id string) {
	s.countKept(importreport.ReasonOwnership, kind, id)
}

func (s *AWSService) countKept(reason importreport.Reason, kind, id string) {
	if id != "" {
		s.CountSkipped(reason, "aws_"+normalizeAWSFilterServiceName(kind), id)
	}
}
