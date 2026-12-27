// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type IBMService struct { //nolint
	terraformutils.Service
}

// stateReason says why an instance in this state is not imported.
func stateReason(state string) importreport.Reason {
	switch state {
	case "deleting", "deleted", "pending_reclamation", "removed":
		return importreport.ReasonDeleted
	}
	return importreport.ReasonNotReady
}
