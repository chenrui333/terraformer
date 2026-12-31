// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/secretmanager/v1"
)

// SecretManagerGenerator imports secret containers. It never lists or
// accesses a version: google_secret_manager_secret_version stores the payload.
type SecretManagerGenerator struct {
	GCPService
}

const secretKind = "secret_manager_secret"

func (g *SecretManagerGenerator) loadSecrets(ctx context.Context, client *secretmanager.Service, project string) error {
	prefix := "projects/" + project + "/secrets/"
	var resources []terraformutils.Resource
	visit := func(secret *secretmanager.Secret) (string, error) {
		// Names carry the project number rather than the requested ID.
		parts := strings.Split(secret.Name, "/")
		if len(parts) != 4 || parts[0] != "projects" || parts[2] != "secrets" || !resourceSegment(parts[3]) {
			return "", errors.New("secretManager: unexpected secret scope")
		}
		name := parts[3]
		if managedByGoogle(secret.Labels) {
			return name, g.ineligible(importreport.ReasonProviderManaged, secretKind, name, "managed by another Google service", g.typed(secretKind, "id", "secret_id"))
		}
		// Like labels, annotations are only read for keys already in state.
		attributes := map[string]string{"project": project, "secret_id": name}
		for key, value := range secret.Annotations {
			attributes["annotations."+key] = value
		}
		if n := len(secret.Annotations); n != 0 {
			attributes["annotations.%"] = strconv.Itoa(n)
		}
		resources = append(resources, terraformutils.NewResource(prefix+name, name, "google_"+secretKind, g.ProviderName,
			seedLabels(attributes, secret.Labels), []string{"labels.", "annotations."}, nil))
		return name, nil
	}
	if names := g.exactNames(secretKind, prefix, "secret_id"); names != nil {
		for _, name := range names {
			secret, err := client.Projects.Secrets.Get(prefix + name).Context(ctx).Do()
			if err != nil {
				if g.absent(secretKind, prefix, name, err) {
					continue
				}
				return fmt.Errorf("get secret: %w", err)
			}
			if got, err := visit(secret); err != nil {
				return err
			} else if got != name {
				return errors.New("secretManager: unexpected secret identity")
			}
		}
		g.Resources = resources
		return nil
	}
	seen := pageTokens{}
	if err := client.Projects.Secrets.List("projects/"+project).Pages(ctx, func(page *secretmanager.ListSecretsResponse) error {
		for _, secret := range page.Secrets {
			if _, err := visit(secret); err != nil {
				return err
			}
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return fmt.Errorf("list secrets: %w", err)
	}
	g.Resources = resources
	return nil
}

func (g *SecretManagerGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, secretmanagerAPI)
	if err != nil {
		return err
	}
	client, err := secretmanager.NewService(ctx, options...)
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
