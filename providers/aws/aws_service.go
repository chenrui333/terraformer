// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"

	"github.com/chenrui333/terraformer/terraformutils"
)

type AWSService struct { //nolint
	terraformutils.Service
	loadConfig func() (aws.Config, error)
	succeeded  atomicCount // completed SDK operations, see loadOptional
	ledger     *skipLedger // set during discovery, see settleSkips
}

// atomicCount can be copied with an unused generator, unlike atomic.Int64.
type atomicCount struct{ n int64 }

func (c *atomicCount) Add(n int64) { atomic.AddInt64(&c.n, n) }
func (c *atomicCount) Load() int64 { return atomic.LoadInt64(&c.n) }

func (s *AWSService) bindConfig(load func() (aws.Config, error)) {
	s.loadConfig = load
}

// Policies, templates and queries use both markers for their own variables:
// ${aws:PrincipalTag/team}, ${aws:username, 'none'} or a literal ${*}. HCL
// has no use for either in a value that AWS returned.
var hclTemplateMarkers = strings.NewReplacer("${", "$${", "%{", "%%{")

func (s *AWSService) generateConfig() (aws.Config, error) {
	load := s.loadConfig
	if load == nil {
		load = s.resolveConfig
	}
	cfg, err := load()
	if err != nil {
		return cfg, err
	}
	return s.countSuccesses(cfg), nil
}

func (s *AWSService) resolveConfig() (aws.Config, error) {
	cfg, err := s.buildBaseConfig()
	if err != nil {
		return cfg, err
	}
	_, err = cfg.Credentials.Retrieve(context.Background())
	return cfg, err
}

func (s *AWSService) buildBaseConfig() (aws.Config, error) {
	region := s.GetArgs()["region"].(string)
	if region != "" {
		if err := terraformutils.SetEnv("AWS_REGION", region); err != nil {
			return aws.Config{}, err
		}
	}
	return loadAWSConfig(context.Background(), s.GetArgs()["profile"].(string), region)
}

func loadAWSConfig(ctx context.Context, profile, region string) (aws.Config, error) {
	var loadOptions []func(*config.LoadOptions) error
	if profile != "" {
		loadOptions = append(loadOptions, config.WithSharedConfigProfile(profile))
	}
	if region != "" {
		loadOptions = append(loadOptions, config.WithRegion(region))
	}
	loadOptions = append(loadOptions, config.WithAssumeRoleCredentialOptions(func(options *stscreds.AssumeRoleOptions) {
		options.TokenProvider = stscreds.StdinTokenProvider
	}))
	return config.LoadDefaultConfig(ctx, loadOptions...)
}

// escapeAwsInterpolation escapes a value exactly as AWS returned it. Call it
// once, before adding Terraform references.
func (*AWSService) escapeAwsInterpolation(str string) string {
	return escapeHCLTemplate(str)
}

func escapeHCLTemplate(str string) string {
	return hclTemplateMarkers.Replace(str)
}

// arnLastSegment returns the substring after the last occurrence of sep in s.
// Used to extract resource names from ARNs and URLs.
func arnLastSegment(s, sep string) string {
	parts := strings.Split(s, sep)
	return parts[len(parts)-1]
}

func (s *AWSService) getAccountNumber(config aws.Config) (*string, error) {
	stsSvc := sts.NewFromConfig(config)
	identity, err := stsSvc.GetCallerIdentity(context.TODO(), &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, err
	}
	return identity.Account, nil
}
