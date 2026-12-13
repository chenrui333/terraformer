// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
)

type discoveryHTTPClient func(*http.Request) (*http.Response, error)

func (f discoveryHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Exercise the service and facade with SDK retries disabled. Do not run in parallel:
// AWSService caches its configuration across generators.
func useDiscoveryClient(t *testing.T, client discoveryHTTPClient) {
	t.Helper()
	previous := configCache
	t.Cleanup(func() { configCache = previous })
	configCache = &aws.Config{
		Region:           "us-east-1",
		Credentials:      aws.AnonymousCredentials{},
		HTTPClient:       client,
		RetryMaxAttempts: 1,
	}
}

func discoveryXML(status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/xml"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

type failedDiscovery struct {
	terraformutils.Service
	err error
}

func (s failedDiscovery) InitResources() error { return s.err }

func TestAwsFacadeDiscoveryErrors(t *testing.T) {
	for _, cause := range []error{
		errors.New("dial tcp: i/o timeout"),
		errors.New("lookup endpoint: no such host"),
		errors.New("x509: certificate is valid for other.example"),
		&smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized"},
	} {
		facade := AwsFacade{service: &failedDiscovery{err: fmt.Errorf("discover: %w", cause)}}
		if err := facade.InitResources(); !errors.Is(err, cause) {
			t.Errorf("InitResources() = %v, want wrapped %v", err, cause)
		}
	}

	unavailable := &smithy.GenericAPIError{Code: "InvalidAction", Message: "Unavailable Operation"}
	facade := AwsFacade{service: &failedDiscovery{err: fmt.Errorf("discover: %w", unavailable)}}
	if err := facade.InitResources(); err != nil {
		t.Fatalf("unsupported service returned %v", err)
	}
}

type facadeImportProviderConfigurer struct {
	terraformutils.Service
	called bool
	err    error
}

func (s *facadeImportProviderConfigurer) ConfigureImportProvider(_ *providerwrapper.ProviderWrapper) error {
	s.called = true
	return s.err
}

func TestAwsFacadeConfigureImportProviderForwardsToService(t *testing.T) {
	service := &facadeImportProviderConfigurer{}
	facade := &AwsFacade{service: service}

	if err := facade.ConfigureImportProvider(nil); err != nil {
		t.Fatalf("ConfigureImportProvider returned error: %v", err)
	}
	if !service.called {
		t.Fatal("ConfigureImportProvider did not forward to wrapped service")
	}
}

func TestAwsFacadeConfigureImportProviderReturnsWrappedError(t *testing.T) {
	wantErr := errors.New("restart failed")
	facade := &AwsFacade{service: &facadeImportProviderConfigurer{err: wantErr}}

	if err := facade.ConfigureImportProvider(nil); !errors.Is(err, wantErr) {
		t.Fatalf("ConfigureImportProvider error = %v, want %v", err, wantErr)
	}
}

func TestAwsFacadeConfigureImportProviderNoop(t *testing.T) {
	facade := &AwsFacade{service: &terraformutils.Service{}}

	if err := facade.ConfigureImportProvider(nil); err != nil {
		t.Fatalf("ConfigureImportProvider without wrapped configurer returned error: %v", err)
	}
}
