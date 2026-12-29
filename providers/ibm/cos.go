// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"fmt"
	"os"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/ibm-cos-sdk-go-v2/aws"
	"github.com/IBM/ibm-cos-sdk-go-v2/credentials/ibmiam"
	"github.com/IBM/ibm-cos-sdk-go-v2/service/s3"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
)

type COSGenerator struct {
	IBMService
}

func (g COSGenerator) loadCOS(cosID string, cosName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		cosID,
		normalizeResourceName(cosName, false),
		"ibm_resource_instance",
		"ibm",
		[]string{})
	return resources
}

var (
	singleSiteLocation  = lazyregexp.New(`^[a-z]{3}[0-9]{2}$`)
	regionalLocation    = lazyregexp.New(`^[a-z]{2}-[a-z]{2,5}[0-9]?$`)
	crossRegionLocation = lazyregexp.New(`^[a-z]{2}$`)
)

func newCOSClient(apiKey, endpoint string) (*s3.Client, error) {
	// The COS v2 static provider disables IAM certificate verification. Let the
	// core authenticator verify TLS and manage token refresh for all instances.
	auth, err := core.NewIamAuthenticatorBuilder().SetApiKey(apiKey).SetURL(GetAuthEndPoint()).Build()
	if err != nil {
		return nil, fmt.Errorf("configuring COS IAM authentication: %w", err)
	}
	return s3.New(s3.Options{
		Region:       "us-south",
		BaseEndpoint: &endpoint,
		UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			creds := aws.Credentials{Source: ibmiam.IBMProvider.StaticProviderName}
			creds.TokenType = "Bearer"
			token, err := auth.GetToken()
			if err != nil {
				return aws.Credentials{}, fmt.Errorf("getting COS IAM token: %w", err)
			}
			creds.AccessToken = token
			return creds, nil
		}),
	}), nil
}

func (g *COSGenerator) addBuckets(client *s3.Client, instanceID string) error {
	// The v2 paginator expects ContinuationToken, but COS extended listings
	// use IsTruncated and the last bucket name, even if we skip that bucket.
	input := &s3.ListBucketsExtendedInput{IBMServiceInstanceId: &instanceID}
	for {
		page, err := client.ListBucketsExtended(context.Background(), input)
		if err != nil {
			return fmt.Errorf("listing COS buckets for %s: %w", instanceID, err)
		}
		if page.IsTruncated == nil {
			return fmt.Errorf("listing COS buckets for %s: missing truncation flag", instanceID)
		}
		previous := aws.ToString(input.Marker)
		for _, b := range page.Buckets {
			if aws.ToString(b.Name) <= previous {
				return fmt.Errorf("listing COS buckets for %s: page without an advancing marker", instanceID)
			}
			constraint := string(b.LocationConstraint)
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
		if !aws.ToBool(page.IsTruncated) {
			return nil
		}
		if len(page.Buckets) == 0 {
			return fmt.Errorf("listing COS buckets for %s: truncated page without an advancing marker", instanceID)
		}
		input.Marker = page.Buckets[len(page.Buckets)-1].Name
	}
}

func (g *COSGenerator) InitResources() error {
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
	}
	// COS lists all buckets for an instance through one public endpoint;
	// the bucket's own location comes from the extended listing.
	endpoint := envFallBack([]string{"IBMCLOUD_COS_ENDPOINT"}, "s3.us-south.cloud-object-storage.appdomain.cloud")
	if !strings.Contains(endpoint, "://") { // The provider accepts both forms.
		endpoint = "https://" + endpoint
	}
	client, err := newCOSClient(bmxConfig.BluemixAPIKey, endpoint)
	if err != nil {
		return err
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	cosInstances, err := serviceInstances(sess, "cloud-object-storage")
	if err != nil {
		return err
	}
	for _, cs := range cosInstances {
		g.Resources = append(g.Resources, g.loadCOS(cs.ID, cs.Name))
		if err := g.addBuckets(client, cs.ID); err != nil {
			return err
		}
	}

	return g.finishInventory()
}

func (g *COSGenerator) PostConvertHook() error {
	// A rule expires objects by age, by date or by delete marker.
	g.OmitZero("ibm_cos_bucket", "expire_rule.days")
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
