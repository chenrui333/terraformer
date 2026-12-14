// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"

	"github.com/chenrui333/terraformer/terraformutils"
)

type AWSService struct { //nolint
	terraformutils.Service
	loadConfig func() (aws.Config, error)
}

func (s *AWSService) bindConfig(load func() (aws.Config, error)) {
	s.loadConfig = load
}

var awsVariable = regexp.MustCompile(`(\${[0-9A-Za-z:]+})`)

func (s *AWSService) generateConfig() (aws.Config, error) {
	if s.loadConfig != nil {
		return s.loadConfig()
	}
	return s.resolveConfig()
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

// for CF interpolation and IAM Policy variables
func (*AWSService) escapeAwsInterpolation(str string) string {
	return awsVariable.ReplaceAllString(str, "$$$1")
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
