// SPDX-License-Identifier: Apache-2.0

package aws

import "github.com/chenrui333/terraformer/terraformutils/importreport"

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
