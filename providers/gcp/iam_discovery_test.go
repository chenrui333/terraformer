// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"net"
	"testing"

	admin "cloud.google.com/go/iam/admin/apiv1"
	"cloud.google.com/go/iam/admin/apiv1/adminpb"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type rolePages struct {
	adminpb.UnimplementedIAMServer
}

func (*rolePages) ListRoles(_ context.Context, req *adminpb.ListRolesRequest) (*adminpb.ListRolesResponse, error) {
	if req.Parent != "projects/demo" {
		return nil, errors.New("unexpected project")
	}
	switch req.PageToken {
	case "":
		return &adminpb.ListRolesResponse{NextPageToken: "next", Roles: []*adminpb.Role{{Name: "projects/demo/roles/retired", Deleted: true}}}, nil
	case "next":
		return &adminpb.ListRolesResponse{Roles: []*adminpb.Role{{Name: "projects/demo/roles/auditor"}}}, nil
	default:
		return nil, errors.New("unexpected token")
	}
}

func TestIAMRolePagination(t *testing.T) {
	ctx := t.Context()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	adminpb.RegisterIAMServer(server, &rolePages{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///iam", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client, err := admin.NewIamClient(ctx, option.WithGRPCConn(conn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	g := IamGenerator{}
	resources, err := g.loadIAMAdmin(ctx, client, "demo", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 1 || resources[0].InstanceState.ID != "projects/demo/roles/auditor" || resources[0].InstanceState.Attributes["role_id"] != "auditor" {
		t.Fatalf("unexpected roles: %v", resources)
	}
}

func TestProjectIAMConditionAmbiguity(t *testing.T) {
	policy := &cloudresourcemanager.Policy{Version: 3}
	for _, expr := range []string{"true", "false"} {
		policy.Bindings = append(policy.Bindings, &cloudresourcemanager.Binding{
			Role: "roles/pubsub.viewer", Members: []string{"user:a@example.org"},
			Condition: &cloudresourcemanager.Expr{Title: "review", Expression: expr},
		})
	}
	g := IamGenerator{}
	if resources, err := g.createIamMemberResources(policy, "demo"); err == nil || len(resources) != 0 {
		t.Fatalf("ambiguous import should fail without partial grants: %v, %v", resources, err)
	}
}
