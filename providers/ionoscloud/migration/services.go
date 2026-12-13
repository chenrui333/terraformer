// SPDX-License-Identifier: Apache-2.0

// Package migration keeps plan validation independent of the IONOS Cloud SDKs.
package migration

import (
	"errors"
	"fmt"
	"strings"
)

// CheckService accepts Terraformer service names and Terraform resource types.
func CheckService(name string) error {
	service := strings.TrimPrefix(name, "ionoscloud_")
	switch service {
	case "dataplatform_cluster", "dataplatform_node_pool":
		return fmt.Errorf("ionoscloud: provider 6.7.14 removed %s; regenerate the plan without it", service)
	case "mongo_user", "dbaas_mongo_user":
		return errors.New("ionoscloud: refresh cannot recover the required MongoDB user password; regenerate the plan without mongo_user")
	case "mongo_cluster_v2":
		return errors.New("ionoscloud: MongoDB v2 requires an unrecoverable initial password; regenerate the plan without mongo_cluster_v2")
	case "dbaas_mongo_cluster":
		return errors.New("ionoscloud: dbaas_mongo_cluster is a documentation path; regenerate the plan with mongo_cluster for MongoDB v1")
	}
	return nil
}
