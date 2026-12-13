// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/api/resource/resourcev1/catalog"
	"github.com/IBM-Cloud/bluemix-go/api/resource/resourcev2/controllerv2"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/ibm-cos-sdk-go/aws/credentials/ibmiam"
	"github.com/chenrui333/terraformer/terraformutils"

	ibmaws "github.com/IBM/ibm-cos-sdk-go/aws"
	cossession "github.com/IBM/ibm-cos-sdk-go/aws/session"
	coss3 "github.com/IBM/ibm-cos-sdk-go/service/s3"
)

type COSGenerator struct {
	IBMService
}

func (g COSGenerator) loadCOS(cosID string, cosName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		cosID,
		normalizeResourceName(cosName, true),
		"ibm_resource_instance",
		"ibm",
		[]string{})
	return resources
}

var (
	singleSiteLocation  = regexp.MustCompile(`^[a-z]{3}[0-9]{2}$`)
	regionalLocation    = regexp.MustCompile(`^[a-z]{2}-[a-z]{2,5}[0-9]?$`)
	crossRegionLocation = regexp.MustCompile(`^[a-z]{2}$`)
)

func (g *COSGenerator) addBuckets(client *coss3.S3, instanceID string) error {
	return client.ListBucketsExtendedPages(&coss3.ListBucketsExtendedInput{}, func(page *coss3.ListBucketsExtendedOutput, _ bool) bool {
		for _, b := range page.Buckets {
			if b.Name == nil || b.LocationConstraint == nil {
				continue
			}
			constraint := *b.LocationConstraint
			split := strings.LastIndexByte(constraint, '-')
			if split < 0 {
				continue
			}
			location, class := constraint[:split], constraint[split+1:]
			switch class {
			case "standard", "vault", "cold", "smart", "flex", "onerate_active":
			default:
				continue
			}
			var kind, field string
			switch {
			case singleSiteLocation.MatchString(location):
				kind, field = "ssl", "single_site_location"
			case regionalLocation.MatchString(location):
				kind, field = "rl", "region_location"
			case crossRegionLocation.MatchString(location):
				kind, field = "crl", "cross_region_location"
			default:
				continue
			}
			// Provider Read only looks for location and class on the first page.
			id := fmt.Sprintf("%s:bucket:%s:meta:%s:%s:public", strings.TrimSuffix(instanceID, "::"), *b.Name, kind, location)
			g.Resources = append(g.Resources, terraformutils.NewResource(id, *b.Name, "ibm_cos_bucket", "ibm",
				map[string]string{
					"resource_instance_id": instanceID,
					"bucket_name":          *b.Name,
					"storage_class":        class,
					"endpoint_type":        "public",
					"force_delete":         "false",
					field:                  location,
				}, nil, nil))
		}
		return true
	})
}

func (g *COSGenerator) InitResources() error {
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	catalogClient, err := catalog.New(sess)
	if err != nil {
		return err
	}

	controllerClient, err := controllerv2.New(sess)
	if err != nil {
		return err
	}

	serviceID, err := catalogClient.ResourceCatalog().FindByName("cloud-object-storage", true)
	if err != nil {
		return err
	}
	query := controllerv2.ServiceInstanceQuery{
		ServiceID: serviceID[0].ID,
	}
	cosInstances, err := controllerClient.ResourceServiceInstanceV2().ListInstances(query)
	if err != nil {
		return err
	}
	authEndpoint := GetAuthEndPoint()
	for _, cs := range cosInstances {
		g.Resources = append(g.Resources, g.loadCOS(cs.ID, cs.Name))
		s3Conf := ibmaws.NewConfig().WithCredentials(ibmiam.NewStaticCredentials(ibmaws.NewConfig(), authEndpoint, os.Getenv("IC_API_KEY"), cs.ID)).WithS3ForcePathStyle(true).WithEndpoint("s3.us-south.cloud-object-storage.appdomain.cloud")
		s3Sess, err := cossession.NewSession()
		if err != nil {
			return err
		}
		if err := g.addBuckets(coss3.New(s3Sess, s3Conf), cs.ID); err != nil {
			return err
		}
	}

	return nil
}

func (g *COSGenerator) PostConvertHook() error {
	for i, r := range g.Resources {
		if r.InstanceInfo.Type != "ibm_cos_bucket" {
			continue
		}
		for _, rt := range g.Resources {
			if rt.InstanceInfo.Type != "ibm_resource_instance" {
				continue
			}
			if r.InstanceState.Attributes["resource_instance_id"] == rt.InstanceState.Attributes["id"] {
				g.Resources[i].Item["resource_instance_id"] = "${ibm_resource_instance." + rt.ResourceName + ".id}"
			}
		}
	}

	return nil
}
