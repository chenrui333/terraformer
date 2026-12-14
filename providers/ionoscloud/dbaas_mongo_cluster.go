// SPDX-License-Identifier: Apache-2.0

package ionoscloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/google/uuid"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type DBaaSMongoClusterGenerator struct {
	Service
}

// The standalone MongoDB SDK is archived and its replacement bundle requires
// AWS SDK v1. Use the Cloud client's pinned transport for the two v1 GETs.
type mongoCluster struct {
	ID       string `json:"id"`
	Metadata struct {
		State string `json:"state"`
	} `json:"metadata"`
	Properties struct {
		DisplayName *string `json:"displayName"`
		Location    string  `json:"location"`
	} `json:"properties"`
}

func mongoClustersURL(endpoint string) string {
	if endpoint == "" {
		endpoint = "https://api.ionos.com"
	}
	const base = "/databases/mongodb"
	return strings.TrimSuffix(ionoscloud.EnsureURLFormat(endpoint), base) + base + "/clusters"
}

func getMongoInventory(cfg *ionoscloud.Configuration, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", cfg.UserAgent)
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	} else {
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}

	for attempt := 1; ; attempt++ {
		resp, err := cfg.HTTPClient.Do(req)
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			return json.NewDecoder(resp.Body).Decode(result)
		}
		_ = resp.Body.Close()
		// Match the service SDK's retry policy for transient GET failures.
		delay := cfg.WaitTime
		switch resp.StatusCode {
		case http.StatusTooManyRequests:
			if after := resp.Header.Get("Retry-After"); after != "" {
				delay, err = time.ParseDuration(after + "s")
				if err != nil || delay < 0 {
					return errors.New("ionoscloud: invalid MongoDB Retry-After header")
				}
			}
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		default:
			return fmt.Errorf("ionoscloud: MongoDB GET returned HTTP %d", resp.StatusCode)
		}
		if attempt >= cfg.MaxRetries {
			return fmt.Errorf("ionoscloud: MongoDB GET returned HTTP %d after %d attempts", resp.StatusCode, attempt)
		}
		time.Sleep(min(delay, cfg.MaxWaitTime))
	}
}

func (g *DBaaSMongoClusterGenerator) InitResources() error {
	cfg := NewClientByType(g.Args[helpers.UsernameArg].(string), g.Args[helpers.PasswordArg].(string),
		g.Args[helpers.TokenArg].(string), "", ionosClient).(*ionoscloud.APIClient).GetConfig()
	cfg.HTTPClient.Timeout = time.Minute
	cfg.HTTPClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := mongoClustersURL(g.Args[helpers.URLArg].(string))
	for _, filter := range g.Filter {
		if filter.ServiceName != "mongo_cluster" || filter.FieldPath != "id" {
			continue
		}
		// Filters intersect during InitialCleanup. One typed ID set is enough
		// to restrict discovery without requiring permission to list clusters.
		for _, id := range filter.AcceptableValues {
			if len(id) != 36 || uuid.Validate(id) != nil {
				return errors.New("ionoscloud: mongo_cluster filters require bare cluster UUIDs")
			}
			var cluster mongoCluster
			if err := getMongoInventory(cfg, endpoint+"/"+id, &cluster); err != nil {
				return err
			}
			if err := g.addCluster(cluster); err != nil {
				return err
			}
		}
		return nil
	}

	var offset int32
	for {
		var page struct {
			Items []mongoCluster `json:"items"`
			Links struct {
				Next string `json:"next"`
			} `json:"_links"`
		}
		if err := getMongoInventory(cfg, endpoint+"?offset="+strconv.Itoa(int(offset)), &page); err != nil {
			return err
		}
		if page.Items == nil {
			return errors.New("ionoscloud: missing MongoDB cluster list")
		}
		for _, cluster := range page.Items {
			if err := g.addCluster(cluster); err != nil {
				return err
			}
		}
		if page.Links.Next == "" {
			return nil
		}
		// Keep the configured API origin; only the offset comes from the link.
		next, err := url.Parse(page.Links.Next)
		if err != nil {
			return errors.New("ionoscloud: invalid MongoDB cluster pagination link")
		}
		n, err := strconv.ParseInt(next.Query().Get("offset"), 10, 32)
		if err != nil || n <= int64(offset) {
			return errors.New("ionoscloud: invalid MongoDB cluster pagination offset")
		}
		offset = int32(n)
	}
}

func (g *DBaaSMongoClusterGenerator) addCluster(cluster mongoCluster) error {
	if cluster.ID == "" || cluster.Metadata.State == "" {
		return errors.New("ionoscloud: MongoDB cluster missing ID or state")
	}
	if cluster.Metadata.State != "AVAILABLE" {
		log.Printf("ionoscloud: skipping MongoDB cluster %s in state %s", cluster.ID, cluster.Metadata.State)
		return nil
	}
	props := cluster.Properties
	if props.DisplayName == nil || props.Location == "" {
		return fmt.Errorf("ionoscloud: MongoDB cluster %s missing name or location", cluster.ID)
	}
	// The provider chooses the client by location and reads by bare ID.
	g.Resources = append(g.Resources, terraformutils.NewResource(
		cluster.ID, *props.DisplayName+"-"+cluster.ID, "ionoscloud_mongo_cluster", helpers.Ionos,
		map[string]string{"location": props.Location}, nil, nil))
	return nil
}

func (g *DBaaSMongoClusterGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		// Read can return the effective sizing of a template. These fields
		// conflict with template_id in configuration, but belong in state.
		if r.InstanceState.Attributes["template_id"] != "" {
			delete(r.Item, "cores")
			delete(r.Item, "ram")
			delete(r.Item, "storage_size")
			delete(r.Item, "storage_type")
		}
	}
	return nil
}
