// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

func TestVerifiedSession(t *testing.T) {
	const account = "123456789012"
	ctx := context.Background()
	calls := 0
	role, session, partition := "AROAFIXTURE", "first", "aws"
	who := account
	cfg := aws.Config{
		Region: "us-west-2", RetryMaxAttempts: 1,
		Credentials: credentials.NewStaticCredentialsProvider("fixture-access", "fixture-secret", "fixture-token"),
		HTTPClient: discoveryHTTPClient(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.FormValue("Action") != "GetCallerIdentity" || !strings.Contains(r.Header.Get("Authorization"), "Credential=fixture-access/") || r.Header.Get("X-Amz-Security-Token") != "fixture-token" {
				t.Fatal("unexpected identity request or signing credentials")
			}
			if who == "denied" {
				return discoveryXML(403, `<ErrorResponse><Error><Code>ExpiredToken</Code><Message>private-canary</Message></Error></ErrorResponse>`)
			}
			return discoveryXML(200, fmt.Sprintf(`<GetCallerIdentityResponse><GetCallerIdentityResult><Arn>arn:%s:sts::%s:assumed-role/reader/%s</Arn><Account>%s</Account><UserId>%s:%s</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>`, partition, who, session, who, role, session))
		}),
	}
	var p AWSProvider
	if err := p.verifySession(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{"sqs", "s3"} {
		if err := p.InitService(service, false); err != nil {
			t.Fatal(err)
		}
	}
	first, err := p.VerifiedImportScope(ctx)
	if err != nil || calls != 2 || len(first) != 64 || strings.Contains(first, account) {
		t.Fatalf("unexpected identity result: calls=%d err=%v", calls, err)
	}
	args := p.DiscoveryArgs()
	var replay AWSProvider
	if err := replay.InitPlan(args); err != nil || replay.region != "us-west-2" || fmt.Sprint(p.GetProviderData()) != fmt.Sprint(replay.GetProviderData()) {
		t.Fatalf("implicit region lost on replay: %v", err)
	}
	p.session.selectors = "sqs:other-prefix"
	if changed, err := p.VerifiedImportScope(ctx); err != nil || changed == first {
		t.Fatalf("different discovery filter reused scope: %v", err)
	}
	p.session.selectors = ""
	refresh := p.GetConfig()
	if refresh.GetAttr("access_key").AsString() != "fixture-access" || refresh.GetAttr("token").AsString() != "fixture-token" || strings.Contains(fmt.Sprint(p.GetProviderData()), "fixture-") {
		t.Fatal("refresh credentials diverged or leaked into generated data")
	}
	session = "renewed"
	if got, err := p.VerifiedImportScope(ctx); err != nil || got != first {
		t.Fatalf("role renewal changed scope: %v", err)
	}
	for _, target := range []*string{&who, &partition, &role, &p.session.cfg.Region} {
		old := *target
		*target = "different"
		if target == &who {
			*target = "222222222222"
		}
		if _, err := p.VerifiedImportScope(ctx); err == nil {
			t.Fatal("accepted a changed identity or region")
		}
		*target = old
	}
	for _, who = range []string{"denied", "bad"} {
		if _, err := p.VerifiedImportScope(ctx); err == nil || strings.Contains(err.Error(), "private-canary") {
			t.Fatalf("expected redacted rejection for %s", who)
		}
	}
	before := calls
	p.session.creds.CanExpire = true
	p.session.creds.Expires = time.Unix(1, 0)
	if _, err := p.VerifiedImportScope(ctx); err == nil || calls != before {
		t.Fatal("expired session was used")
	}
	cfg.ConfigSources = []any{config.SharedConfig{ServicesSectionName: "custom"}}
	if err := p.verifySession(ctx, cfg); err == nil || calls != before {
		t.Fatal("accepted custom service endpoints")
	}
	t.Setenv("AWS_ENDPOINT_URL_STS", "http://localhost.invalid")
	if err := p.PrepareImport(ctx, nil); err == nil || p.session != nil {
		t.Fatal("custom endpoint retained verified session")
	}
}
