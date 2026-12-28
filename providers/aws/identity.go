// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

var accountNumber = lazyregexp.New(`^[0-9]{12}$`)

type verifiedSession struct {
	cfg       aws.Config
	creds     aws.Credentials
	caller    verifiedCaller
	selectors string
}

type verifiedCaller struct {
	scope, account, partition string
}

func checkAWSEndpoints() error {
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if name == "AWS_USE_FIPS_ENDPOINT" || name == "AWS_USE_DUALSTACK_ENDPOINT" {
			continue
		}
		if value != "" && strings.HasPrefix(name, "AWS_") && (strings.HasPrefix(name, "AWS_ENDPOINT_URL") || strings.HasSuffix(name, "_ENDPOINT")) {
			return errors.New("aws: remove custom endpoint overrides before verified discovery")
		}
	}
	return nil
}

// PrepareImport runs before starting the plugin. Resolve profile chains and MFA
// once, then give both SDKs the same temporary snapshot, never process env.
func (p *AWSProvider) PrepareImport(ctx context.Context, services []string) error {
	p.session = nil
	p.loadConfig = nil
	if err := checkAWSEndpoints(); err != nil {
		return err
	}
	region := p.region
	if region == GlobalRegion {
		region = MainRegionPublicPartition
	}
	cfg, err := loadAWSConfig(ctx, p.profile, region)
	if err != nil {
		return errors.New("aws: could not resolve the selected profile")
	}
	if err := p.verifySession(ctx, cfg); err != nil {
		return err
	}
	if slices.Contains(services, "sqs") {
		p.session.selectors = "sqs:" + os.Getenv("SQS_PREFIX")
	}
	if slices.Contains(services, "sg") {
		if mode := groupRuleMode(); mode != groupRulesInline {
			p.session.selectors += "\x00sg:" + mode
		}
	}
	return nil
}

func (p *AWSProvider) DiscoveryArgs() []string {
	return []string{p.region, p.profile}
}

// InitPlan must not change the process profile or resolve an editable path.
func (p *AWSProvider) InitPlan(args []string) error {
	if len(args) != 2 || args[0] == "" {
		return errors.New("aws: regenerate the plan with a resolved region")
	}
	*p = AWSProvider{region: args[0], profile: args[1]}
	return nil
}

func (p *AWSProvider) verifySession(ctx context.Context, cfg aws.Config) error {
	if cfg.Region == "" {
		return errors.New("aws: set an explicit region or configure a default region")
	}
	if cfg.BaseEndpoint != nil {
		return errors.New("aws: custom SDK endpoints cannot establish inventory ownership")
	}
	for _, source := range cfg.ConfigSources {
		shared, ok := source.(config.SharedConfig)
		if !ok {
			continue
		}
		for current := &shared; current != nil; current = current.Source {
			if current.BaseEndpoint != "" || current.ServicesSectionName != "" {
				return errors.New("aws: remove shared profile endpoint overrides before verified discovery")
			}
		}
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil || !creds.HasKeys() || creds.Expired() {
		return errors.New("aws: unable to obtain valid credentials; renew the selected session")
	}
	cfg.Credentials = credentials.StaticCredentialsProvider{Value: creds}
	s := &verifiedSession{cfg: cfg, creds: creds}
	s.caller, err = s.identity(ctx)
	if err != nil {
		return err
	}
	if p.region == NoRegion {
		p.region = cfg.Region
	}
	p.session = s
	p.loadConfig = func() (aws.Config, error) { return s.cfg, nil }
	return nil
}

func (s *verifiedSession) identity(ctx context.Context) (verifiedCaller, error) {
	var empty verifiedCaller
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if s.creds.Expired() {
		return empty, errors.New("aws: credentials expired; renew and rerun discovery")
	}
	caller, err := sts.NewFromConfig(s.cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, errors.New("aws: STS GetCallerIdentity failed; check credentials and region")
	}
	account := aws.ToString(caller.Account)
	principal, err := arn.Parse(aws.ToString(caller.Arn))
	id := aws.ToString(caller.UserId)
	if err != nil || !accountNumber.MatchString(account) || principal.AccountID != account || principal.Partition == "" || principal.Region != "" || id == "" {
		return empty, errors.New("aws: STS returned an incomplete or inconsistent identity")
	}
	// Session names change on renewal. Bind to the role's immutable unique
	// ID as well as its name so deleting and recreating it is not adoption.
	if principal.Service == "sts" && strings.HasPrefix(principal.Resource, "assumed-role/") {
		parts := strings.Split(principal.Resource, "/")
		role, session, ok := strings.Cut(id, ":")
		if len(parts) != 3 || parts[1] == "" || parts[2] == "" || !ok || role == "" || session != parts[2] {
			return empty, errors.New("aws: invalid STS assumed-role identity")
		}
		principal.Resource = "assumed-role/" + parts[1]
		id = role
	} else {
		user, isUser := strings.CutPrefix(principal.Resource, "user/")
		federated, isFederated := strings.CutPrefix(principal.Resource, "federated-user/")
		switch {
		case principal.Service == "iam" && principal.Resource == "root" && id == account:
		case principal.Service == "iam" && isUser && user != "" && !strings.HasSuffix(user, "/"):
		case principal.Service == "sts" && isFederated && federated != "" && id == account+":"+federated:
		default:
			return empty, errors.New("aws: unsupported STS principal")
		}
	}
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte(principal.String()+"\x00"+id+"\x00"+s.cfg.Region)))
	return verifiedCaller{scope: scope, account: account, partition: principal.Partition}, nil
}

// VerifiedImportScope checks the pinned session again at publication, not per resource.
func (p *AWSProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	if p.session == nil {
		return "", errors.New("aws: missing verified discovery session; rerun discovery")
	}
	got, err := p.session.identity(ctx)
	if err != nil {
		return "", err
	}
	if got != p.session.caller {
		return "", errors.New("aws: identity changed during import; refusing publication")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(got.scope+"\x00"+p.session.selectors))), nil
}
