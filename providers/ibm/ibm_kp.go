// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/session"
	kp "github.com/IBM/keyprotect-go-client"
	"github.com/chenrui333/terraformer/terraformutils"
)

type KPGenerator struct {
	IBMService
}

func (g KPGenerator) loadKP(kpID, kpName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		kpID,
		normalizeResourceName(kpName, false),
		"ibm_resource_instance",
		"ibm",
		[]string{})
	return resource
}

func (g KPGenerator) loadkPKeys(kpKeyCRN, kpKeyName string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		kpKeyCRN,
		normalizeResourceName(kpKeyName, false),
		"ibm_kms_key",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g KPGenerator) loadkPKeyAliases(kpKeyCRN, kpKeyAlias string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:alias:%s", kpKeyAlias, kpKeyCRN),
		normalizeResourceName(kpKeyAlias, false),
		"ibm_kms_key_alias",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g KPGenerator) loadKpKeyPolicies(kpKeyCRN string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		kpKeyCRN,
		normalizeResourceName("kp_policies", false),
		"ibm_kms_key_policies",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g *KPGenerator) InitResources() error {
	region := g.Args["region"].(string)
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	kpInstances, err := serviceInstances(sess, "kms")
	if err != nil {
		return err
	}
	kpurl := fmt.Sprintf("https://%s.kms.cloud.ibm.com", region)
	options := kp.ClientConfig{
		// The provider also accepts the full path, which this client adds itself.
		BaseURL:  strings.TrimSuffix(envFallBack([]string{"IBMCLOUD_KP_API_ENDPOINT"}, kpurl), "/api/v2/keys"),
		APIKey:   os.Getenv("IC_API_KEY"),
		TokenURL: GetAuthEndPoint(),
		Verbose:  kp.VerboseFailOnly,
	}

	client, err := kp.New(options, kp.DefaultTransport())
	if err != nil {
		return err
	}
	return g.addInstances(client, region, kpInstances)
}

func (g *KPGenerator) addInstances(client *kp.Client, region string, instances []models.ServiceInstanceV2) error {
	for _, kpInstance := range instances {
		if kpInstance.RegionID == "" {
			return fmt.Errorf("key protect instance %q has no region", kpInstance.ID)
		}
		// The list has every region of the account, but the endpoint of one
		// region does not know the instances of another.
		if kpInstance.RegionID != region {
			continue
		}
		g.Resources = append(g.Resources, g.loadKP(kpInstance.ID, kpInstance.Name))
		resourceName := parentID("ibm_resource_instance", kpInstance.ID)
		client.Config.InstanceID = kpInstance.Guid

		if err := g.addKeys(client, resourceName); err != nil {
			return err
		}
	}
	return g.finishInventory()
}

type keyInventory interface {
	GetKeys(context.Context, int, int) (*kp.Keys, error)
	GetPolicies(context.Context, string) ([]kp.Policy, error)
}

func (g *KPGenerator) addKeys(client keyInventory, resourceName string) error {
	// NumberOfKeys counts this response, not the entire collection.
	const limit = 100
	offset := 0
	keys, err := cursorPages(func(_ *string) (page[kp.Key], error) {
		output, err := client.GetKeys(context.Background(), limit, offset)
		if err != nil || output == nil {
			return page[kp.Key]{}, pageError(err)
		}
		p := page[kp.Key]{items: output.Keys}
		if len(output.Keys) == limit {
			offset += limit
			p.next = strconv.Itoa(offset)
		}
		return p, nil
	}, func(key *kp.Key) *string { return &key.ID })
	if err != nil {
		return fmt.Errorf("listing Key Protect keys: %w", err)
	}
	for _, key := range keys {
		var dependsOn []string
		dependsOn = append(dependsOn,
			resourceName)
		resource := g.loadkPKeys(key.CRN, key.Name, dependsOn)
		g.Resources = append(g.Resources, resource)
		dependsOn = append(dependsOn, parentID("ibm_kms_key", key.CRN))
		for _, alias := range key.Aliases {
			g.Resources = append(g.Resources, g.loadkPKeyAliases(key.CRN, alias, dependsOn))
		}

		policies, err := client.GetPolicies(context.Background(), key.ID)
		if err != nil {
			return fmt.Errorf("unable to get Key Protect policies for key %q: %w", key.ID, err)
		}
		// The provider reads all policies for one key CRN as a single resource.
		if len(policies) != 0 {
			g.Resources = append(g.Resources, g.loadKpKeyPolicies(key.CRN, dependsOn))
		}
	}
	return nil
}

func (g *KPGenerator) PostConvertHook() error {
	for i, rk := range g.Resources {
		if rk.InstanceInfo.Type != "ibm_kms_key" {
			continue
		}

		for _, ri := range g.Resources {
			if ri.InstanceInfo.Type != "ibm_resource_instance" {
				continue
			}

			if rk.InstanceState.Attributes["instance_id"] == ri.InstanceState.Attributes["guid"] {
				g.Resources[i].Item["instance_id"] = "${ibm_resource_instance." + ri.ResourceName + ".guid}"
			}
		}
	}

	for i, ra := range g.Resources {
		if ra.InstanceInfo.Type != "ibm_kms_key_alias" {
			continue
		}
		for _, rk := range g.Resources {
			if rk.InstanceInfo.Type != "ibm_kms_key" {
				continue
			}
			if ra.InstanceState.Attributes["instance_id"] == rk.InstanceState.Attributes["instance_id"] && ra.InstanceState.Attributes["key_id"] == rk.InstanceState.Attributes["key_id"] {
				g.Resources[i].Item["instance_id"] = "${ibm_kms_key." + rk.ResourceName + ".instance_id}"
				g.Resources[i].Item["key_id"] = "${ibm_kms_key." + rk.ResourceName + ".key_id}"
			}
		}
	}

	for i, rp := range g.Resources {
		if rp.InstanceInfo.Type != "ibm_kms_key_policies" {
			continue
		}
		for _, rk := range g.Resources {
			if rk.InstanceInfo.Type != "ibm_kms_key" {
				continue
			}
			if rp.InstanceState.Attributes["instance_id"] == rk.InstanceState.Attributes["instance_id"] && rp.InstanceState.Attributes["key_id"] == rk.InstanceState.Attributes["key_id"] {
				g.Resources[i].Item["instance_id"] = "${ibm_kms_key." + rk.ResourceName + ".instance_id}"
				g.Resources[i].Item["key_id"] = "${ibm_kms_key." + rk.ResourceName + ".key_id}"
			}
		}
	}
	return nil
}
