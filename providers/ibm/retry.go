// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

// Every client of the IBM SDK needs EnableRetries, because it repeats nothing by
// default. Discovery sends nothing but reads. Call the method directly: a helper
// for all clients would link all their methods.
const readRetries = 4

// longestRetryWait applies if IBM Cloud does not name a time to wait.
var longestRetryWait = 30 * time.Second

func newVPCClient(apiKey, region string) (*vpcv1.VpcV1, error) {
	client, err := vpcv1.NewVpcV1(&vpcv1.VpcV1Options{
		URL:           GetVPCEndPoint(region),
		Authenticator: &core.IamAuthenticator{ApiKey: apiKey, URL: GetAuthEndPoint()},
	})
	if err != nil {
		return nil, err
	}
	client.EnableRetries(readRetries, longestRetryWait)
	return client, nil
}
