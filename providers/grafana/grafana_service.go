// SPDX-License-Identifier: Apache-2.0

package grafana

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/hashicorp/go-cleanhttp"
)

type GrafanaService struct { //nolint
	terraformutils.Service
}

func (s *GrafanaService) buildClient() (*http.Client, error) {
	transport := cleanhttp.DefaultPooledTransport()
	transport.TLSClientConfig = &tls.Config{}

	// TLS Config
	tlsKey := s.Args["tls_key"].(string)
	tlsCert := s.Args["tls_cert"].(string)
	caCert := s.Args["ca_cert"].(string)
	insecure := s.Args["insecure_skip_verify"].(bool)

	if caCert != "" {
		ca, err := os.ReadFile(caCert)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			return nil, errors.New("invalid Grafana CA certificate")
		}
		transport.TLSClientConfig.RootCAs = pool
	}

	if tlsKey != "" && tlsCert != "" {
		cert, err := tls.LoadX509KeyPair(tlsCert, tlsKey)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig.Certificates = []tls.Certificate{cert}
	}

	if insecure {
		transport.TLSClientConfig.InsecureSkipVerify = true
	}

	return &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

var validUID = lazyregexp.New(`^[a-zA-Z0-9_-]+$`)

// Discovery needs only search metadata. The Terraform plugin reads each
// selected dashboard or folder once, in the configured organization.
func (s *GrafanaService) search(kind, resourceType string) error {
	client, err := s.buildClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	endpoint, err := url.JoinPath(s.Args["url"].(string), "api/search")
	if err != nil {
		return errors.New("invalid Grafana endpoint")
	}
	auth := s.Args["auth"].(string)
	org := strconv.Itoa(s.Args["org_id"].(int))
	seen := make(map[string]bool)
	var resources []terraformutils.Resource
	for page := 1; ; page++ {
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s?type=%s&limit=1000&page=%d", endpoint, kind, page), nil)
		if err != nil {
			return errors.New("invalid Grafana search request")
		}
		if user, pass, ok := strings.Cut(auth, ":"); ok {
			req.SetBasicAuth(user, pass)
		} else {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		req.Header.Set("X-Grafana-Org-Id", org)
		hits, err := searchPage(client, req)
		if err != nil {
			return fmt.Errorf("grafana %s page %d: %w", kind, page, err)
		}
		if len(hits) == 0 {
			s.Resources = resources
			return nil
		}
		for _, hit := range hits {
			if hit.Type != kind || !validUID.MatchString(hit.UID) || seen[hit.UID] {
				return fmt.Errorf("invalid or repeated Grafana %s UID on page %d", kind, page)
			}
			if kind == "dash-folder" {
				// The provider interprets a numeric UID as a legacy database ID.
				if _, err := strconv.ParseInt(hit.UID, 10, 64); err == nil {
					return errors.New("cannot safely import a numeric Grafana folder UID")
				}
			}
			seen[hit.UID] = true
			resources = append(resources, terraformutils.NewSimpleResource(hit.UID, hit.UID, resourceType, "grafana", nil))
		}
	}
}

// Filter against public UIDs before qualifying refresh IDs. Token clients
// otherwise default to org 0 even with the org_id provider argument set.
func (s *GrafanaService) InitialCleanup() {
	s.Service.InitialCleanup()
	prefix := strconv.Itoa(s.Args["org_id"].(int)) + ":"
	for i := range s.Resources {
		state := s.Resources[i].InstanceState
		if !strings.HasPrefix(state.ID, prefix) {
			state.ID = prefix + state.ID
		}
	}
}

type searchHit struct {
	UID  string `json:"uid"`
	Type string `json:"type"`
}

func searchPage(client *http.Client, req *http.Request) ([]searchHit, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search returned HTTP %d", resp.StatusCode)
	}
	var hits []searchHit
	dec := json.NewDecoder(resp.Body)
	if dec.Decode(&hits) != nil || hits == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid Grafana search response")
	}
	return hits, nil
}
