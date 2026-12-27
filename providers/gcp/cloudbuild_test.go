// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"

	cloudbuild "cloud.google.com/go/cloudbuild/apiv1/v2"
	"cloud.google.com/go/cloudbuild/apiv1/v2/cloudbuildpb"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type triggerPages struct {
	cloudbuildpb.UnimplementedCloudBuildServer
}

func (triggerPages) ListBuildTriggers(_ context.Context, req *cloudbuildpb.ListBuildTriggersRequest) (*cloudbuildpb.ListBuildTriggersResponse, error) {
	switch req.Parent + " " + req.PageToken {
	case "projects/demo/locations/global ":
		return &cloudbuildpb.ListBuildTriggersResponse{Triggers: []*cloudbuildpb.BuildTrigger{{Id: "g1", Name: "deploy"}}}, nil
	case "projects/demo/locations/us-central1 ":
		return &cloudbuildpb.ListBuildTriggersResponse{NextPageToken: "next", Triggers: []*cloudbuildpb.BuildTrigger{{Id: "r1", Name: "deploy"}}}, nil
	case "projects/demo/locations/us-central1 next":
		return &cloudbuildpb.ListBuildTriggersResponse{Triggers: []*cloudbuildpb.BuildTrigger{{Id: "r2", Name: "test"}}}, nil
	case "projects/demo/locations/europe-west1 ":
		return &cloudbuildpb.ListBuildTriggersResponse{NextPageToken: "denied", Triggers: []*cloudbuildpb.BuildTrigger{{Id: "r3", Name: "deploy"}}}, nil
	}
	if strings.HasPrefix(req.Parent, "projects/empty/") {
		return &cloudbuildpb.ListBuildTriggersResponse{}, nil
	}
	if req.Parent == "projects/regional/locations/us-central1" {
		return &cloudbuildpb.ListBuildTriggersResponse{Triggers: []*cloudbuildpb.BuildTrigger{{Id: "r1", Name: "deploy"}}}, nil
	}
	return nil, status.Error(codes.PermissionDenied, "denied")
}

func triggerClient(t *testing.T) *cloudbuild.Client {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	cloudbuildpb.RegisterCloudBuildServer(server, triggerPages{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///cloudbuild", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client, err := cloudbuild.NewClient(t.Context(), option.WithGRPCConn(conn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestCloudBuildTriggersOfEachLocation(t *testing.T) {
	client := triggerClient(t)
	for region, want := range map[string][]string{
		"": {"g1  "},
		"us-central1": {
			"projects/demo/locations/us-central1/triggers/r1 us-central1 r1",
			"projects/demo/locations/us-central1/triggers/r2 us-central1 r2",
		},
		"europe-west1": nil,
	} {
		g := &CloudBuildGenerator{}
		globalArgs(g, region)
		err := g.loadTriggers(t.Context(), client, "demo")
		var got []string
		for _, r := range g.Resources {
			got = append(got, r.InstanceState.ID+" "+r.InstanceState.Attributes["location"]+" "+r.InstanceState.Attributes["trigger_id"])
		}
		if (err != nil) != (want == nil) || !slices.Equal(got, want) {
			t.Errorf("region %q: got %q and %v, want %q", region, got, err, want)
		}
	}
}

func TestGlobalCloudBuildTriggersAreReported(t *testing.T) {
	client := triggerClient(t)
	unselected := []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "google_cloudbuild_trigger", Unselected: 1}}
	denied := []importreport.Skip{{Reason: importreport.ReasonPermission, Type: "google_cloudbuild_trigger", Lists: 1}}
	for _, tc := range []struct {
		name, project, region string
		regions               []string
		filter                string
		want                  []importreport.Skip
	}{
		{"regions without global", "demo", "us-central1", []string{"us-central1", "us-east1"}, "", unselected},
		{"with global", "demo", "us-central1", []string{"us-central1", "global"}, "", nil},
		{"not the first region", "demo", "us-central1", []string{"us-east1", "us-central1"}, "", nil},
		{"unknown regions", "demo", "us-central1", nil, "", nil},
		{"no global triggers", "empty", "us-central1", []string{"us-central1"}, "", nil},
		{"global list denied", "regional", "us-central1", []string{"us-central1"}, "", denied},
		{"global list denied, with global", "regional", "us-central1", []string{"us-central1", "global"}, "", nil},
		{"selected by ID", "demo", "us-central1", []string{"us-central1"}, "cloudbuild_trigger=projects/demo/locations/us-central1/triggers/r1", nil},
	} {
		var skips importreport.Skips
		g := &CloudBuildGenerator{}
		globalArgs(g, tc.region)
		g.GetArgs()["regions"] = tc.regions
		g.CollectSkips(&skips)
		if tc.filter != "" {
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
		}
		if err := g.loadTriggers(t.Context(), client, tc.project); err != nil || !slices.Equal(skips.All(), tc.want) {
			t.Errorf("%s: got skips %v and %v, want %v", tc.name, skips.All(), err, tc.want)
		}
	}
}

func TestCloudRunWithoutRegionIsReported(t *testing.T) {
	for _, tc := range []struct {
		regions []string
		want    []importreport.Skip
	}{
		{[]string{"global"}, []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "google_cloud_run_v2_service", Unselected: 1}}},
		// Another pass of this command imports the region.
		{[]string{"global", "us-central1"}, nil},
	} {
		var skips importreport.Skips
		g := &CloudRunGenerator{}
		globalArgs(g, "")
		g.GetArgs()["regions"] = tc.regions
		g.CollectSkips(&skips)
		if err := g.InitResources(); err != nil || !slices.Equal(skips.All(), tc.want) {
			t.Errorf("%v: got skips %v and %v, want %v", tc.regions, skips.All(), err, tc.want)
		}
	}
}
