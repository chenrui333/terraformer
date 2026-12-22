// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

var kmsAllowEmptyValues = []string{"tags."}

type KmsGenerator struct {
	AWSService
}

// Aliases and grants can target customer keys that aws_kms_key cannot own.
// In particular its Read rejects replicas, and it cannot recreate imported material.
type kmsTarget struct {
	customer bool
	key      bool
}

func (g *KmsGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	client := kms.NewFromConfig(config)
	all := !awsHasTypedFilter(g.Filter, "kms_key") && !awsHasTypedFilter(g.Filter, "kms_alias") && !awsHasTypedFilter(g.Filter, "kms_grant")
	keys := all || awsHasApplicableFilter(g.Filter, "kms_key")
	aliases := all || awsHasApplicableFilter(g.Filter, "kms_alias")
	grants := all || awsHasApplicableFilter(g.Filter, "kms_grant")
	targets := make(map[string]kmsTarget)
	if keys || grants {
		if err := g.addKeys(client, targets, keys, grants); err != nil {
			return err
		}
	}
	if aliases {
		return g.addAliases(client, targets)
	}
	return nil
}

func describeKMSTarget(client *kms.Client, targets map[string]kmsTarget, id string) (kmsTarget, error) {
	if target, ok := targets[id]; ok {
		return target, nil
	}
	out, err := client.DescribeKey(context.TODO(), &kms.DescribeKeyInput{KeyId: aws.String(id)})
	if err != nil {
		var missing *types.NotFoundException
		if errors.As(err, &missing) {
			return kmsTarget{}, nil
		}
		return kmsTarget{}, fmt.Errorf("describing KMS key %s: %w", id, err)
	}
	key := out.KeyMetadata
	if key == nil || StringValue(key.KeyId) != id {
		return kmsTarget{}, fmt.Errorf("DescribeKey returned no matching KMS key for %s", id)
	}
	// Keys without usable material still have manageable aliases and grants.
	// Unavailable only means that a custom key store is disconnected.
	customer := false
	if key.KeyManager == types.KeyManagerTypeCustomer {
		switch key.KeyState {
		case types.KeyStateEnabled, types.KeyStateDisabled, types.KeyStateUnavailable,
			types.KeyStatePendingImport, types.KeyStateUpdating:
			customer = true
		}
	}
	primary := !aws.ToBool(key.MultiRegion) || (key.MultiRegionConfiguration != nil &&
		key.MultiRegionConfiguration.MultiRegionKeyType == types.MultiRegionKeyTypePrimary)
	// Updating means that the primary Region is changing.
	target := kmsTarget{customer: customer, key: customer && primary &&
		key.Origin != types.OriginTypeExternal && key.KeyState != types.KeyStateUpdating}
	targets[id] = target
	return target, nil
}

// Return the bare IDs of keys that can own a selected grant, or nil for all.
// Grant IDs contain the key as ListGrants returns it, usually as an ARN.
func (g *KmsGenerator) grantKeys() map[string]bool {
	grants := awsLookupValues(g.Filter, "kms_grant", "id")
	keys := awsLookupValues(g.Filter, "kms_grant", "key_id")
	if grants == nil && keys == nil {
		return nil
	}
	selected := map[string]bool{}
	for key := range keys {
		selected[arnLastSegment(key, "/")] = true
	}
	if grants == nil {
		return selected
	}
	owners := map[string]bool{}
	for grant := range grants {
		if i := strings.LastIndexByte(grant, ':'); i > 0 {
			if key := arnLastSegment(grant[:i], "/"); keys == nil || selected[key] {
				owners[key] = true
			}
		}
	}
	return owners
}

func (g *KmsGenerator) addKeys(client *kms.Client, targets map[string]kmsTarget, keys, grants bool) error {
	ids := awsTypedIDFilterValues(g.Filter, "kms_key")
	owners := g.grantKeys()
	seen := awsPageTokens{}
	p := kms.NewListKeysPaginator(client, &kms.ListKeysInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListKeys", page.NextMarker, page.Truncated); err != nil {
			return err
		}
		for _, key := range page.Keys {
			id := StringValue(key.KeyId)
			selected := keys && awsIDFilterAllows(ids, id)
			withGrants := grants && (owners == nil || owners[id])
			if id == "" || (!selected && !withGrants) {
				continue
			}
			target, err := describeKMSTarget(client, targets, id)
			if err != nil {
				return err
			}
			if selected && target.key {
				// The provider reads rotation only for AWS_KMS keys; without its
				// default, keys in custom stores would plan an update.
				resource := terraformutils.NewResource(id, id, "aws_kms_key", "aws", map[string]string{
					"key_id": id, "bypass_policy_lockout_safety_check": "false", "enable_key_rotation": "false",
				}, kmsAllowEmptyValues, nil)
				resource.SlowQueryRequired = true
				g.Resources = append(g.Resources, resource)
			}
			if withGrants && target.customer {
				if err := g.addGrants(key.KeyId, client); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *KmsGenerator) addAliases(client *kms.Client, targets map[string]kmsTarget) error {
	ids := awsTypedIDFilterValues(g.Filter, "kms_alias")
	seen := awsPageTokens{}
	p := kms.NewListAliasesPaginator(client, &kms.ListAliasesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAliases", page.NextMarker, page.Truncated); err != nil {
			return err
		}
		for _, alias := range page.Aliases {
			name, id := StringValue(alias.AliasName), StringValue(alias.TargetKeyId)
			if name == "" || id == "" || strings.HasPrefix(name, "alias/aws/") || !awsIDFilterAllows(ids, name) {
				continue
			}
			target, err := describeKMSTarget(client, targets, id)
			if err != nil {
				return err
			}
			if target.customer {
				resource := terraformutils.NewSimpleResource(name, name, "aws_kms_alias", "aws", kmsAllowEmptyValues)
				resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
				resource.SlowQueryRequired = true
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *KmsGenerator) addGrants(keyID *string, client *kms.Client) error {
	seen := awsPageTokens{}
	p := kms.NewListGrantsPaginator(client, &kms.ListGrantsInput{KeyId: keyID})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			var missing *types.NotFoundException
			if errors.As(err, &missing) && len(seen) == 0 {
				return nil
			}
			return fmt.Errorf("listing grants for KMS key %s: %w", *keyID, err)
		}
		if err := seen.check("ListGrants", page.NextMarker, page.Truncated); err != nil {
			return err
		}
		for _, grant := range page.Grants {
			grantID := *grant.KeyId + ":" + *grant.GrantId
			// The API doesn't return this delete-time option. A missing default
			// would replace the grant.
			resource := terraformutils.NewResource(grantID, grantID, "aws_kms_grant", "aws",
				map[string]string{"retire_on_delete": "false"}, kmsAllowEmptyValues, nil)
			resource.SlowQueryRequired = true
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func (g *KmsGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type == "aws_kms_key" {
			wrapSecretPolicy(resource.Item)
			// Read flattens an absent period to zero, which the schema rejects.
			if resource.InstanceState.Attributes["rotation_period_in_days"] == "0" {
				delete(resource.Item, "rotation_period_in_days")
			}
		}
	}
	return nil
}
