// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type rejectedService struct{ terraformutils.Service }

func (*rejectedService) InitResources() error {
	return errors.New("ExpiredToken: provider returned canary-private-value")
}

type cancellableDiscovery struct{ rejectedService }

func (*cancellableDiscovery) InitResourcesContext(ctx context.Context) error {
	return ctx.Err()
}

func TestDiscoveryUsesImportContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	provider := &testProvider{name: "sample"}
	provider.Service = &cancellableDiscovery{}
	options := ImportOptions{run: &importRun{ctx: ctx}}
	if _, err := initServiceResources("service", provider, options, nil, importreport.New()); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation from discovery, got %v", err)
	}
}

func TestDiscoveryDiagnosticPrivacy(t *testing.T) {
	for _, verbose := range []bool{true, false} {
		provider := &testProvider{name: "sample"}
		provider.Service = &rejectedService{}
		report := importreport.New()
		var out bytes.Buffer
		old := log.Writer()
		log.SetOutput(&out)
		err := initAllServicesResources(terraformutils.NewProvidersMapping(provider), ImportOptions{Resources: []string{"first", "second"}, Verbose: verbose}, "session", nil, report)
		log.SetOutput(old)
		if err != nil {
			t.Errorf("a failed service ended the discovery: %v", err)
		}
		if err := report.WriteJSON(&out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "canary-private-value") {
			t.Fatal("raw discovery failure leaked to log or report")
		}
		if !report.IsAuthFailed("session") || !strings.Contains(out.String(), "skipped") || !strings.Contains(out.String(), "first") {
			t.Fatalf("lost auth classification or service context: %s", out.String())
		}
	}
}
