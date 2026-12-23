// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
)

func elastiCacheTestDiscovery(t *testing.T, respond func(action string) (int, string)) (*ElastiCacheGenerator, *elasticacheSDKReader) {
	t.Helper()
	service := discoveryService(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			return nil, err
		}
		action := req.PostForm.Get("Action")
		status, body := respond(action)
		if status == 200 {
			body = "<" + action + "Response><" + action + "Result>" + body + "</" + action + "Result></" + action + "Response>"
		}
		return discoveryXML(status, body)
	})
	cfg, err := service.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	return &ElastiCacheGenerator{}, (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
}

func TestElastiCacheClustersExcludeReplicationGroupMembers(t *testing.T) {
	g, svc := elastiCacheTestDiscovery(t, func(string) (int, string) {
		return 200, `<CacheClusters>
			<CacheCluster><CacheClusterId>sessions-001</CacheClusterId><CacheClusterStatus>available</CacheClusterStatus><ReplicationGroupId>sessions</ReplicationGroupId></CacheCluster>
			<CacheCluster><CacheClusterId>pages</CacheClusterId><CacheClusterStatus>available</CacheClusterStatus></CacheCluster>
			<CacheCluster><CacheClusterId>old</CacheClusterId><CacheClusterStatus>deleting</CacheClusterStatus></CacheCluster>
		</CacheClusters>`
	})
	if err := g.loadCacheClusters(svc); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "pages" {
		t.Fatalf("resources = %v, want only pages", g.Resources)
	}
}

func TestElastiCacheOptionalDiscoveryFailures(t *testing.T) {
	loaders := map[string]func(*ElastiCacheGenerator, *elasticacheSDKReader) error{
		"GlobalReplicationGroups": func(g *ElastiCacheGenerator, svc *elasticacheSDKReader) error {
			return g.loadGlobalReplicationGroups(svc, "us-west-2")
		},
		"ServerlessCaches": (*ElastiCacheGenerator).loadServerlessCaches,
		"UserGroups":       (*ElastiCacheGenerator).loadUserGroups,
		"Users":            (*ElastiCacheGenerator).loadUsers,
	}
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{400, `<ErrorResponse><Error><Code>UnsupportedOperation</Code><Message>failed</Message></Error></ErrorResponse>`, ""},
		{403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>failed</Message></Error></ErrorResponse>`, "AccessDenied"},
		{200, `<Marker>again</Marker><NextToken>again</NextToken>`, "repeat"},
	} {
		for name, load := range loaders {
			g, svc := elastiCacheTestDiscovery(t, func(string) (int, string) { return tc.status, tc.body })
			err := load(g, svc)
			if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("%s status %d: error = %v, want %q", name, tc.status, err, tc.want)
			}
		}
	}
}

func TestElastiCacheReplicationGroupTopology(t *testing.T) {
	shard := func(members int) elasticachetypes.NodeGroup {
		return elasticachetypes.NodeGroup{NodeGroupMembers: make([]elasticachetypes.NodeGroupMember, members)}
	}
	global := func(role string) *elasticachetypes.GlobalReplicationGroupInfo {
		return &elasticachetypes.GlobalReplicationGroupInfo{
			GlobalReplicationGroupId: aws.String("abcde-orders"), GlobalReplicationGroupMemberRole: aws.String(role),
		}
	}
	fields := []string{
		"num_cache_clusters", "num_node_groups", "replicas_per_node_group", "node_group_configuration",
		"global_replication_group_id", "engine_version",
	}
	for _, tc := range []struct {
		name  string
		group elasticachetypes.ReplicationGroup
		want  string
	}{
		{"cluster mode disabled", elasticachetypes.ReplicationGroup{NodeGroups: []elasticachetypes.NodeGroup{shard(2)}},
			"num_cache_clusters global_replication_group_id engine_version"},
		{"cluster mode enabled", elasticachetypes.ReplicationGroup{ClusterEnabled: aws.Bool(true), NodeGroups: []elasticachetypes.NodeGroup{shard(2), shard(2)}},
			"num_node_groups replicas_per_node_group global_replication_group_id engine_version"},
		{"uneven shards", elasticachetypes.ReplicationGroup{ClusterEnabled: aws.Bool(true), NodeGroups: []elasticachetypes.NodeGroup{shard(2), shard(3)}},
			"node_group_configuration global_replication_group_id engine_version"},
		{"global primary", elasticachetypes.ReplicationGroup{NodeGroups: []elasticachetypes.NodeGroup{shard(2)}, GlobalReplicationGroupInfo: global("PRIMARY")},
			"num_cache_clusters engine_version"},
		{"global secondary", elasticachetypes.ReplicationGroup{NodeGroups: []elasticachetypes.NodeGroup{shard(2)}, GlobalReplicationGroupInfo: global("SECONDARY")},
			"num_cache_clusters global_replication_group_id"},
	} {
		tc.group.ReplicationGroupId = aws.String("orders")
		r := newElastiCacheReplicationGroupResource(tc.group)
		var kept []string
		for _, field := range fields {
			if !slices.Contains(r.IgnoreKeys, "^"+field+"$") {
				kept = append(kept, field)
			}
		}
		if got := strings.Join(kept, " "); got != tc.want {
			t.Errorf("%s: kept %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestElastiCacheUserPasswordRequirement(t *testing.T) {
	for kind, want := range map[elasticachetypes.AuthenticationType]string{
		elasticachetypes.AuthenticationTypeNoPassword: "true",
		elasticachetypes.AuthenticationTypePassword:   "false",
		elasticachetypes.AuthenticationTypeIam:        "false",
	} {
		r := newElastiCacheUserResource(elasticachetypes.User{
			UserId: aws.String("app"), Authentication: &elasticachetypes.Authentication{Type: kind},
		})
		if got := r.InstanceState.Attributes["no_password_required"]; got != want {
			t.Errorf("%s: no_password_required = %s, want %s", kind, got, want)
		}
		// The provider rejects the API's "no-password" value as an argument.
		if got := slices.Contains(r.IgnoreKeys, "^authentication_mode$"); strconv.FormatBool(got) != want {
			t.Errorf("%s: authentication_mode ignored = %v, want %s", kind, got, want)
		}
	}
}

func TestElastiCacheStatusImportable(t *testing.T) {
	tests := []struct {
		name   string
		status string
		want   bool
	}{
		{name: "available", status: "available", want: true},
		{name: "active", status: "active", want: true},
		{name: "modifying", status: "modifying", want: true},
		{name: "creating", status: "creating", want: true},
		{name: "empty", status: "", want: false},
		{name: "deleting", status: "deleting", want: false},
		{name: "delete failed wording", status: "DELETE-FAILED", want: false},
		{name: "create failed", status: "CREATE-FAILED", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := elastiCacheStatusImportable(tt.status)
			if got != tt.want {
				t.Fatalf("elastiCacheStatusImportable() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestElastiCacheGlobalReplicationGroupIDSuffix(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "generated id", id: "abcde-orders", want: "orders"},
		{name: "generated id with hyphen suffix", id: "abcde-prod-orders", want: "prod-orders"},
		{name: "short id", id: "orders", want: "orders"},
		{name: "six chars without separator", id: "abcdef", want: "abcdef"},
		{name: "empty", id: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := elastiCacheGlobalReplicationGroupIDSuffix(tt.id)
			if got != tt.want {
				t.Fatalf("elastiCacheGlobalReplicationGroupIDSuffix() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestElastiCacheUserImportable(t *testing.T) {
	tests := []struct {
		name string
		user elasticachetypes.User
		want bool
	}{
		{
			name: "no password user",
			user: elasticachetypes.User{
				UserId: aws.String("reader"),
				Status: aws.String("active"),
				Authentication: &elasticachetypes.Authentication{
					Type: elasticachetypes.AuthenticationTypeNoPassword,
				},
			},
			want: true,
		},
		{
			name: "iam user",
			user: elasticachetypes.User{
				UserId: aws.String("app"),
				Status: aws.String("active"),
				Authentication: &elasticachetypes.Authentication{
					Type: elasticachetypes.AuthenticationTypeIam,
				},
			},
			want: true,
		},
		{
			name: "password user",
			user: elasticachetypes.User{
				UserId: aws.String("admin"),
				Status: aws.String("active"),
				Authentication: &elasticachetypes.Authentication{
					Type: elasticachetypes.AuthenticationTypePassword,
				},
			},
			want: true,
		},
		{
			name: "deleting user",
			user: elasticachetypes.User{
				UserId: aws.String("old"),
				Status: aws.String("deleting"),
				Authentication: &elasticachetypes.Authentication{
					Type: elasticachetypes.AuthenticationTypeNoPassword,
				},
			},
			want: false,
		},
		{
			name: "missing auth",
			user: elasticachetypes.User{UserId: aws.String("legacy"), Status: aws.String("active")},
			want: true,
		},
		{
			name: "account default user",
			user: elasticachetypes.User{UserId: aws.String("default"), Status: aws.String("active")},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := elastiCacheUserImportable(tt.user)
			if got != tt.want {
				t.Fatalf("elastiCacheUserImportable() = %v, want %v", got, tt.want)
			}
		})
	}
}
