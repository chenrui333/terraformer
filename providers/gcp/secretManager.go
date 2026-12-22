// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/secretmanager/v1"
)

// SecretManagerGenerator imports secret containers. It never lists or
// accesses a version: google_secret_manager_secret_version stores the payload.
type SecretManagerGenerator struct {
	GCPService
}

func (g *SecretManagerGenerator) loadSecrets(ctx context.Context, client *secretmanager.Service, project string) error {
	var resources []terraformutils.Resource
	seen := pageTokens{}
	if err := client.Projects.Secrets.List("projects/"+project).Pages(ctx, func(page *secretmanager.ListSecretsResponse) error {
		for _, secret := range page.Secrets {
			// Names carry the project number rather than the requested ID.
			parts := strings.Split(secret.Name, "/")
			if len(parts) != 4 || parts[0] != "projects" || parts[2] != "secrets" || !resourceSegment(parts[3]) {
				return errors.New("secretManager: unexpected secret scope")
			}
			name := parts[3]
			if managedByGoogle(secret.Labels) {
				log.Printf("secretManager: skipping service-managed secret %s", name)
				continue
			}
			// Like labels, annotations are only read for keys already in state.
			attributes := map[string]string{"project": project, "secret_id": name}
			for key, value := range secret.Annotations {
				attributes["annotations."+key] = value
			}
			if n := len(secret.Annotations); n != 0 {
				attributes["annotations.%"] = strconv.Itoa(n)
			}
			resources = append(resources, terraformutils.NewResource("projects/"+project+"/secrets/"+name, name,
				"google_secret_manager_secret", g.ProviderName, seedLabels(attributes, secret.Labels), []string{"labels.", "annotations."}, nil))
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return fmt.Errorf("list secrets: %w", err)
	}
	g.Resources = resources
	return nil
}

func (g *SecretManagerGenerator) InitResources() error {
	ctx := context.Background()
	client, err := secretmanager.NewService(ctx)
	if err != nil {
		return err
	}
	return g.loadSecrets(ctx, client, g.GetArgs()["project"].(string))
}

// Automatic replication without a customer key is an empty auto block, which
// conversion drops. The provider requires exactly one replication policy.
func (g *SecretManagerGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceState.Attributes["replication.0.auto.#"] == "1" && r.Item["replication"] == nil {
			r.Item["replication"] = []interface{}{map[string]interface{}{"auto": []interface{}{map[string]interface{}{}}}}
		}
	}
	return nil
}
