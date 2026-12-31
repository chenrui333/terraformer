// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"google.golang.org/api/cloudkms/v1"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	kmsRing = "kms_key_ring"
	kmsKey  = "kms_crypto_key"
)

type KmsGenerator struct {
	GCPService
}

func (g *KmsGenerator) loadKeyRings(ctx context.Context, client *cloudkms.Service, project string) error {
	root := "projects/" + project
	rings, keys := g.selects(kmsRing, kmsKey), g.selects(kmsKey, kmsRing)
	if (!rings || g.typed(kmsRing, "id")) && (!keys || g.typed(kmsKey, "id")) {
		return g.loadExact(ctx, client, project, rings, keys)
	}
	locations, err := g.locations(func(visit func(string)) error {
		seen := pageTokens{}
		return client.Projects.Locations.List(root).Pages(ctx, func(page *cloudkms.ListLocationsResponse) error {
			for _, location := range page.Locations {
				visit(location.LocationId)
			}
			return seen.next(page.NextPageToken)
		})
	})
	if err != nil {
		return fmt.Errorf("list kms locations: %w", err)
	}
	var resources []terraformutils.Resource
	for _, location := range locations {
		prefix := root + "/locations/" + location + "/keyRings/"
		seen := pageTokens{}
		if err := client.Projects.Locations.KeyRings.List(root+"/locations/"+location).Pages(ctx, func(page *cloudkms.ListKeyRingsResponse) error {
			for _, ring := range page.KeyRings {
				name, ok := strings.CutPrefix(ring.Name, prefix)
				if !ok || !resourceSegment(name) {
					return errors.New("kms: unexpected key ring scope")
				}
				// Cloud KMS Autokey creates this ring and the keys in it.
				if name == "autokey" && !slices.Contains(g.values(kmsRing, "id"), ring.Name) {
					log.Printf("kms: skipping Autokey ring %s; select its ID to import it", ring.Name)
					g.CountSkipped(importreport.ReasonOperatorInput, "google_"+kmsRing, ring.Name) // a user can own a ring of this name
					continue
				}
				if rings {
					resources = append(resources, g.ringResource(project, location, ring.Name))
				}
				if !keys || !g.ringSelected(ring.Name) {
					continue
				}
				owned, err := g.loadKeys(ctx, client, project, location, ring.Name)
				if err != nil {
					return err
				}
				resources = append(resources, owned...)
			}
			return seen.next(page.NextPageToken)
		}); err != nil {
			return fmt.Errorf("list kms key rings: %w", err)
		}
	}
	g.Resources = resources
	return nil
}

// Exact IDs need read access to those objects only, not to any list.
func (g *KmsGenerator) loadExact(ctx context.Context, client *cloudkms.Service, project string, rings, keys bool) error {
	root := "projects/" + project
	var resources []terraformutils.Resource
	if rings {
		for _, id := range g.values(kmsRing, "id") {
			location, _, ok := g.locationID(root, "keyRings", id)
			if !ok {
				continue
			}
			ring, err := client.Projects.Locations.KeyRings.Get(id).Context(ctx).Do()
			if err != nil {
				return fmt.Errorf("get kms key ring: %w", err)
			}
			if ring.Name != id {
				return errors.New("kms: unexpected key ring identity")
			}
			resources = append(resources, g.ringResource(project, location, id))
		}
	}
	if keys {
		for _, id := range g.values(kmsKey, "id") {
			ring, name, _ := strings.Cut(id, "/cryptoKeys/")
			location, _, ok := g.locationID(root, "keyRings", ring)
			if !ok || !resourceSegment(name) {
				continue
			}
			key, err := client.Projects.Locations.KeyRings.CryptoKeys.Get(id).Context(ctx).Do()
			if err != nil {
				return fmt.Errorf("get kms crypto key: %w", err)
			}
			if key.Name != id {
				return errors.New("kms: unexpected crypto key identity")
			}
			resources = append(resources, g.keyResource(project, location, ring, name, key.Labels))
		}
	}
	g.Resources = resources
	return nil
}

func (g *KmsGenerator) ringResource(project, location, ring string) terraformutils.Resource {
	name := ring[strings.LastIndexByte(ring, '/')+1:]
	return terraformutils.NewResource(ring, location+"_"+name, "google_"+kmsRing, g.ProviderName,
		map[string]string{"project": project, "location": location, "name": name}, nil, nil)
}

// Like Google's importer, seed both halves of the read URL.
func (g *KmsGenerator) keyResource(project, location, ring, name string, labels map[string]string) terraformutils.Resource {
	return terraformutils.NewResource(ring+"/cryptoKeys/"+name,
		project+"_"+location+"_"+ring[strings.LastIndexByte(ring, '/')+1:]+"_"+name, "google_"+kmsKey, g.ProviderName,
		seedLabels(map[string]string{"key_ring": ring, "name": name}, labels), labelValues, nil)
}

func (g *KmsGenerator) ringSelected(ring string) bool {
	ids := g.values(kmsKey, "id")
	return matchesValue(g.values(kmsKey, "key_ring"), ring) &&
		(ids == nil || slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, ring+"/cryptoKeys/") }))
}

func (g *KmsGenerator) loadKeys(ctx context.Context, client *cloudkms.Service, project, location, ring string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	seen := pageTokens{}
	err := client.Projects.Locations.KeyRings.CryptoKeys.List(ring).Pages(ctx, func(page *cloudkms.ListCryptoKeysResponse) error {
		for _, key := range page.CryptoKeys {
			name, ok := strings.CutPrefix(key.Name, ring+"/cryptoKeys/")
			if !ok || !resourceSegment(name) {
				return errors.New("kms: unexpected crypto key scope")
			}
			resources = append(resources, g.keyResource(project, location, ring, name, key.Labels))
		}
		return seen.next(page.NextPageToken)
	})
	if err != nil {
		return nil, fmt.Errorf("list kms crypto keys for %s: %w", ring, err)
	}
	return resources, nil
}

func (g *KmsGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, cloudkmsAPI)
	if err != nil {
		return err
	}
	client, err := cloudkms.NewService(ctx, options...)
	if err != nil {
		return err
	}
	return g.loadKeyRings(ctx, client, g.GetArgs()["project"].(string))
}

func (g *KmsGenerator) PostConvertHook() error {
	rings := make(map[string]string)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_"+kmsRing {
			rings[r.InstanceState.ID] = "${google_kms_key_ring." + r.ResourceName + ".id}"
		}
	}
	for _, r := range g.Resources {
		if ring, ok := r.Item["key_ring"].(string); ok && rings[ring] != "" {
			r.Item["key_ring"] = rings[ring]
		}
	}
	return nil
}
