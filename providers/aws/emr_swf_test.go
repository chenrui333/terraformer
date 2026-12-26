// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestEndedEMRClusters(t *testing.T) {
	discover := func(t *testing.T, filter string) (*EmrGenerator, error) {
		g := &EmrGenerator{AWSService: discoveryAnswers(func(operation, request string) (int, string) {
			if operation != "ListClusters" {
				return 200, ""
			}
			var input struct{ ClusterStates []string }
			if err := json.Unmarshal([]byte(request), &input); err != nil {
				t.Error(err)
			}
			type status struct{ State string }
			type cluster struct {
				ID     string `json:"Id"`
				Name   string
				Status status
			}
			var clusters []cluster
			for _, c := range []cluster{
				{"j-waiting", "etl", status{"WAITING"}}, {"j-running", "ml", status{"RUNNING"}},
				{"j-terminating", "etl", status{"TERMINATING"}}, {"j-ended", "etl", status{"TERMINATED"}},
				{"j-failed", "etl", status{"TERMINATED_WITH_ERRORS"}},
			} {
				if len(input.ClusterStates) == 0 || slices.Contains(input.ClusterStates, c.Status.State) {
					clusters = append(clusters, c)
				}
			}
			body, err := json.Marshal(map[string]any{"Clusters": clusters})
			if err != nil {
				t.Error(err)
			}
			return 200, string(body)
		})}
		if filter != "" {
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		return g, g.InitResources()
	}
	g, err := discover(t, "")
	if err != nil {
		t.Fatal(err)
	}
	assertResourceIDs(t, g.Resources, "aws_emr_cluster j-waiting", "aws_emr_cluster j-running")
	for _, filter := range []string{"emr_cluster=j-ended", "emr_cluster=j-failed", "emr_cluster=j-terminating", "Name=id;Value=j-ended"} {
		if _, err := discover(t, filter); err == nil {
			t.Errorf("%s: wanted an error for an ended cluster", filter)
		}
	}
	g, err = discover(t, "emr_cluster=j-waiting")
	g.InitialCleanup()
	if err != nil {
		t.Fatal(err)
	}
	assertResourceIDs(t, g.Resources, "aws_emr_cluster j-waiting")
}

func TestDeprecatedSWFDomains(t *testing.T) {
	discover := func(t *testing.T, filter string) (*SWFGenerator, error) {
		g := &SWFGenerator{AWSService: discoveryAnswers(func(_, request string) (int, string) {
			var input struct{ RegistrationStatus string }
			if err := json.Unmarshal([]byte(request), &input); err != nil {
				t.Error(err)
			}
			if input.RegistrationStatus == "DEPRECATED" {
				return 200, `{"domainInfos":[{"name":"retired","status":"DEPRECATED"}]}`
			}
			return 200, `{"domainInfos":[{"name":"orders","status":"REGISTERED"}]}`
		})}
		if filter != "" {
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		return g, g.InitResources()
	}
	for _, filter := range []string{"", "swf_domain=orders"} {
		g, err := discover(t, filter)
		if err != nil {
			t.Fatal(err)
		}
		assertResourceIDs(t, g.Resources, "aws_swf_domain orders")
	}
	if _, err := discover(t, "swf_domain=retired"); err == nil {
		t.Error("wanted an error for a deprecated domain")
	}
}
