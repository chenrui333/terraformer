// SPDX-License-Identifier: Apache-2.0

// Command yandex-api serves the read-only gRPC methods used by Terraformer
// and the pinned Yandex provider inside the network-isolated fixture container.
package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"sync"

	"github.com/yandex-cloud/go-genproto/yandex/cloud/compute/v1"
	"github.com/yandex-cloud/go-genproto/yandex/cloud/endpoint"
	"github.com/yandex-cloud/go-genproto/yandex/cloud/vpc/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const folder = "fixture-folder"

func main() {
	creds, err := credentials.NewServerTLSFromFile("cert.pem", "key.pem")
	if err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:443")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(creds), grpc.UnaryInterceptor(audit), grpc.UnknownServiceHandler(unknown))
	endpoint.RegisterApiEndpointServiceServer(server, &catalog{})
	vpc.RegisterNetworkServiceServer(server, &networks{})
	vpc.RegisterSubnetServiceServer(server, &subnets{})
	compute.RegisterDiskServiceServer(server, &disks{})
	compute.RegisterInstanceServiceServer(server, &instances{})
	fmt.Println("ready")
	if err := server.Serve(listener); err != nil {
		log.Fatal(err)
	}
}

type catalog struct {
	endpoint.UnimplementedApiEndpointServiceServer
}

func (*catalog) List(context.Context, *endpoint.ListApiEndpointsRequest) (*endpoint.ListApiEndpointsResponse, error) {
	return &endpoint.ListApiEndpointsResponse{Endpoints: []*endpoint.ApiEndpoint{
		{Id: "iam", Address: "services.fixture.test:443"},
		{Id: "compute", Address: "services.fixture.test:443"},
		{Id: "vpc", Address: "services.fixture.test:443"},
	}}, nil
}

// Multiple provider reads can run concurrently. Pair each event with exactly
// one response from the Python harness, without logging any request metadata.
var (
	mu      sync.Mutex
	replies = bufio.NewScanner(os.Stdin)
)

func report(operation string) (string, bool) {
	mu.Lock()
	defer mu.Unlock()
	fmt.Println(operation)
	ok := replies.Scan()
	return replies.Text(), ok
}

// audit reports every call that the catalog rejects. Only the harness denies
// permission, so any other failure is a request the fixture does not model.
func audit(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	response, err := next(ctx, req)
	if code := status.Code(err); code != codes.OK && code != codes.PermissionDenied {
		report("unhandled:" + info.FullMethod + " " + code.String())
	}
	return response, err
}

func unknown(_ any, stream grpc.ServerStream) error {
	method, _ := grpc.MethodFromServerStream(stream)
	report("unhandled:" + method)
	return status.Error(codes.Unimplemented, "unknown service")
}

func record(ctx context.Context, operation string) error {
	auth := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(auth) != 1 || auth[0] != "Bearer "+os.Getenv("YC_TOKEN") {
		return status.Error(codes.Unauthenticated, "expected fixture IAM token")
	}
	reply, ok := report(operation)
	if !ok {
		return status.Error(codes.Internal, "fixture disconnected")
	}
	if reply != "ok" {
		return status.Error(codes.PermissionDenied, reply)
	}
	return nil
}

type listRequest interface {
	GetFolderId() string
	GetPageToken() string
}

func page[T any](ctx context.Context, req listRequest, kind string, items []T) ([]T, string, error) {
	if req.GetFolderId() != folder {
		return nil, "", status.Error(codes.InvalidArgument, "unexpected folder")
	}
	switch req.GetPageToken() {
	case "":
		return items[:1], kind + "-cursor", record(ctx, "list:"+kind+":first")
	case kind + "-cursor":
		return items[1:], "", record(ctx, "list:"+kind+":next")
	default:
		return nil, "", status.Error(codes.InvalidArgument, "unexpected page token")
	}
}

func get[T interface{ GetId() string }](ctx context.Context, id string, items []T) (T, error) {
	for _, item := range items {
		if item.GetId() == id {
			return item, record(ctx, "get:"+id)
		}
	}
	var zero T
	return zero, status.Error(codes.NotFound, "unknown resource")
}

var (
	created = &timestamppb.Timestamp{Seconds: 1700000000}
	nets    = []*vpc.Network{
		{Id: "network-1", FolderId: folder, CreatedAt: created, Name: "blue", Labels: map[string]string{"env": "test"}},
		{Id: "network-2", FolderId: folder, CreatedAt: created, Name: "green"},
	}
	subs = []*vpc.Subnet{
		{Id: "subnet-1", FolderId: folder, CreatedAt: created, Name: "blue-a", NetworkId: "network-1", ZoneId: "ru-central1-a", V4CidrBlocks: []string{"10.1.0.0/24"}},
		{Id: "subnet-2", FolderId: folder, CreatedAt: created, Name: "green-a", NetworkId: "network-2", ZoneId: "ru-central1-a", V4CidrBlocks: []string{"10.2.0.0/24"}},
	}
	// The plugin reads the placement group directly from the policy message.
	volumes = []*compute.Disk{
		{
			Id: "disk-1", FolderId: folder, CreatedAt: created, Name: "blue-boot", ZoneId: "ru-central1-a",
			TypeId: "network-ssd", Status: compute.Disk_READY, Size: 32 << 30, BlockSize: 4096,
			DiskPlacementPolicy: &compute.DiskPlacementPolicy{PlacementGroupId: "placement-1"},
		},
		{
			Id: "disk-2", FolderId: folder, CreatedAt: created, Name: "green-boot", ZoneId: "ru-central1-a",
			TypeId: "network-hdd", Status: compute.Disk_READY, Size: 64 << 30, BlockSize: 4096,
			DiskPlacementPolicy: &compute.DiskPlacementPolicy{PlacementGroupId: "placement-2"},
		},
	}
	vms = []*compute.Instance{
		machine("1", compute.NetworkSettings_STANDARD),
		machine("2", compute.NetworkSettings_SOFTWARE_ACCELERATED),
	}
)

func machine(n string, acceleration compute.NetworkSettings_Type) *compute.Instance {
	return &compute.Instance{
		Id: "instance-" + n, FolderId: folder, CreatedAt: created, Name: "vm-" + n,
		ZoneId: "ru-central1-a", PlatformId: "standard-v3", Fqdn: "vm-" + n + ".auto.internal",
		Status:           compute.Instance_RUNNING,
		Resources:        &compute.Resources{Cores: 2, Memory: 4 << 30, CoreFraction: 100},
		BootDisk:         &compute.AttachedDisk{DiskId: "disk-" + n, DeviceName: "boot", Mode: compute.AttachedDisk_READ_WRITE},
		SchedulingPolicy: &compute.SchedulingPolicy{},
		PlacementPolicy:  &compute.PlacementPolicy{},
		MetadataOptions:  &compute.MetadataOptions{},
		NetworkSettings:  &compute.NetworkSettings{Type: acceleration},
		NetworkInterfaces: []*compute.NetworkInterface{{
			Index: "0", SubnetId: "subnet-" + n, PrimaryV4Address: &compute.PrimaryAddress{Address: "10." + n + ".0.10"},
		}},
	}
}

type networks struct {
	vpc.UnimplementedNetworkServiceServer
}

func (*networks) List(ctx context.Context, req *vpc.ListNetworksRequest) (*vpc.ListNetworksResponse, error) {
	items, token, err := page(ctx, req, "network", nets)
	return &vpc.ListNetworksResponse{Networks: items, NextPageToken: token}, err
}

func (*networks) Get(ctx context.Context, req *vpc.GetNetworkRequest) (*vpc.Network, error) {
	return get(ctx, req.NetworkId, nets)
}

func (*networks) ListSubnets(ctx context.Context, req *vpc.ListNetworkSubnetsRequest) (*vpc.ListNetworkSubnetsResponse, error) {
	for _, subnet := range subs {
		if subnet.NetworkId == req.NetworkId {
			return &vpc.ListNetworkSubnetsResponse{Subnets: []*vpc.Subnet{subnet}}, record(ctx, "subnets:"+req.NetworkId)
		}
	}
	return nil, status.Error(codes.NotFound, "unknown network")
}

type subnets struct {
	vpc.UnimplementedSubnetServiceServer
}

func (*subnets) List(ctx context.Context, req *vpc.ListSubnetsRequest) (*vpc.ListSubnetsResponse, error) {
	items, token, err := page(ctx, req, "subnet", subs)
	return &vpc.ListSubnetsResponse{Subnets: items, NextPageToken: token}, err
}

func (*subnets) Get(ctx context.Context, req *vpc.GetSubnetRequest) (*vpc.Subnet, error) {
	return get(ctx, req.SubnetId, subs)
}

type disks struct {
	compute.UnimplementedDiskServiceServer
}

func (*disks) List(ctx context.Context, req *compute.ListDisksRequest) (*compute.ListDisksResponse, error) {
	items, token, err := page(ctx, req, "disk", volumes)
	return &compute.ListDisksResponse{Disks: items, NextPageToken: token}, err
}

func (*disks) Get(ctx context.Context, req *compute.GetDiskRequest) (*compute.Disk, error) {
	return get(ctx, req.DiskId, volumes)
}

type instances struct {
	compute.UnimplementedInstanceServiceServer
}

func (*instances) List(ctx context.Context, req *compute.ListInstancesRequest) (*compute.ListInstancesResponse, error) {
	items, token, err := page(ctx, req, "instance", vms)
	return &compute.ListInstancesResponse{Instances: items, NextPageToken: token}, err
}

func (*instances) Get(ctx context.Context, req *compute.GetInstanceRequest) (*compute.Instance, error) {
	if req.View != compute.InstanceView_FULL {
		return nil, status.Error(codes.InvalidArgument, "expected full instance read")
	}
	return get(ctx, req.InstanceId, vms)
}
