// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestLambdaImageSelectionLeavesChildDiscoveryIndependent(t *testing.T) {
	const functions = "/2015-03-31/functions"
	const base = "arn:aws:lambda:us-west-2:123456789012:function:"
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == functions && r.URL.RawQuery == "":
			fmt.Fprintf(w, `{"Functions":[{"FunctionName":"zip","FunctionArn":"%szip","PackageType":"Zip"},
				{"FunctionName":"other","FunctionArn":"%sother","PackageType":"Image"}],"NextMarker":"more"}`, base, base)
		case r.URL.Path == functions && r.URL.Query().Get("Marker") == "more":
			fmt.Fprintf(w, `{"Functions":[{"FunctionName":"worker","FunctionArn":"%sworker","PackageType":"Image"}]}`, base)
		case r.URL.Path == functions+"/"+base+"worker":
			fmt.Fprintf(w, `{"Configuration":{"FunctionName":"worker","FunctionArn":"%sworker","PackageType":"Image","State":"Active","LastUpdateStatus":"Successful"},"Code":{"ImageUri":"example.test/worker:v2"}}`, base)
		case r.URL.Path == functions+"/zip/aliases":
			fmt.Fprint(w, `{"Aliases":[{"Name":"prod"}]}`)
		default:
			t.Errorf("unexpected parent or sibling read: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
		}
	})
	g := &LambdaGenerator{}
	if err := g.ParseFilters([]string{"Type=aws_lambda_function;Name=package_type;Value=Image", "Type=lambda_function;Name=function_name;Value=worker", "lambda_alias=zip/prod"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discoverLambda(reader); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != base+"worker" || g.Resources[1].InstanceState.ID != "zip/prod" {
		t.Fatalf("wrong image or child selection: %+v", g.Resources)
	}
}

func TestLambdaImagePreflightIntersectsGlobalAndTypedIdentity(t *testing.T) {
	const functions = "/2015-03-31/functions"
	const base = "arn:aws:lambda:us-west-2:123456789012:function:"
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case functions:
			fmt.Fprintf(w, `{"Functions":[{"FunctionName":"other","FunctionArn":"%sother","PackageType":"Image"},
				{"FunctionName":"worker","FunctionArn":"%sworker","PackageType":"Image"}]}`, base, base)
		case functions + "/" + base + "worker":
			fmt.Fprintf(w, `{"Configuration":{"FunctionName":"worker","FunctionArn":"%sworker","PackageType":"Image","State":"Active","LastUpdateStatus":"Successful"},"Code":{"ImageUri":"example.test/worker:v2"}}`, base)
		case functions + "/" + base + "other":
			t.Error("read excluded image function")
			w.WriteHeader(http.StatusForbidden)
		default:
			// Global selectors retain independent permission and event scans.
			if !strings.HasSuffix(r.URL.Path, "/policy") && !strings.HasSuffix(r.URL.Path, "/event-invoke-config/list") {
				t.Errorf("unexpected read: %s", r.URL)
			}
			fmt.Fprint(w, `{"Policy":"{}"}`)
		}
	})
	for _, filter := range []string{"Name=id;Value='" + base + "worker'", "Name=function_name;Value=worker",
		"Type=lambda_function;Name=arn;Value='" + base + "worker'", "Type=lambda_function;Name=function_name;Value=worker"} {
		g := &LambdaGenerator{}
		if err := g.ParseFilters([]string{"Type=lambda_function;Name=package_type;Value=Image",
			"Type=lambda_function;Name=function_name;Value=worker:other", filter}); err != nil {
			t.Fatal(err)
		}
		if _, err := g.addFunctions(reader); err != nil {
			t.Fatal(err)
		}
		if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != base+"worker" {
			t.Fatalf("wrong image selection for %s: %+v", filter, g.Resources)
		}
	}
}

func TestLambdaImageKeepsIdleFunctions(t *testing.T) {
	const arn = "arn:aws:lambda:us-west-2:123456789012:function:worker"
	for _, state := range []string{"Inactive", "Deactivated", "ActiveNonInvocable"} {
		t.Run(state, func(t *testing.T) {
			reader := lambdaTestReader(t, func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"Configuration":{"FunctionName":"worker","FunctionArn":"%s","PackageType":"Image","State":"%s",
					"LastUpdateStatus":"Successful"},"Code":{"ImageUri":"example.test/worker:v2"}}`, arn, state)
			})
			g := &LambdaGenerator{}
			if err := g.addLambdaImage(reader, "worker", arn); err != nil || len(g.Resources) != 1 {
				t.Fatalf("dropped a settled function: %v, %v", g.Resources, err)
			}
		})
	}
}

func TestLambdaImageFailurePreservesPriorInventory(t *testing.T) {
	const functions = "/2015-03-31/functions"
	const arn = "arn:aws:lambda:us-west-2:123456789012:function:worker"
	const config = `{"FunctionName":"worker","FunctionArn":"` + arn + `","PackageType":"Image","State":"Active","LastUpdateStatus":"Successful"}`
	const detail = `{"Configuration":` + config + `,"Code":{"ImageUri":"example.test/worker:v2"}}`
	for _, tc := range []struct{ name, response, reason string }{
		{"resolved only", strings.Replace(detail, "ImageUri", "ResolvedImageUri", 1), "image_uri"},
		{"in flight", strings.Replace(detail, "Successful", "InProgress", 1), "stable"},
		{"pending", strings.Replace(detail, `"Active"`, `"Pending"`, 1), "stable"},
		{"failed update", strings.Replace(detail, "Successful", "Failed", 1), "last update failed"},
		{"failed creation", strings.Replace(detail, `"Active"`, `"Failed"`, 1), "creation failed"},
		{"different parent", strings.Replace(detail, arn, arn+"-other", 1), "identity"},
		{"tags unavailable", strings.Replace(detail, `"Code":`, `"TagsError":{"Message":"not-for-logs"},"Code":`, 1), "incomplete"},
		{"variables", strings.Replace(detail, `"State":`, `"Environment":{"Variables":{"API_KEY":"not-for-logs"}},"State":`, 1), "environment"},
		{"environment unreadable", strings.Replace(detail, `"State":`, `"Environment":{"Error":{"Message":"not-for-logs"}},"State":`, 1), "environment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case functions:
					fmt.Fprint(w, `{"Functions":[`+config+`]}`)
				case functions + "/" + arn:
					fmt.Fprint(w, tc.response)
				default:
					t.Errorf("unexpected discovery call: %s", r.URL)
					w.WriteHeader(http.StatusForbidden)
				}
			})
			g := &LambdaGenerator{}
			g.Resources = []terraformutils.Resource{terraformutils.NewSimpleResource("previous", "previous", "aws_lambda_function", "aws", nil)}
			if err := g.ParseFilters([]string{"Type=lambda_function;Name=package_type;Value=Image"}); err != nil {
				t.Fatal(err)
			}
			err := g.discoverLambda(reader)
			if err == nil || !strings.Contains(err.Error(), tc.reason) || strings.Contains(err.Error(), "not-for-logs") {
				t.Fatalf("wrong diagnostic for incomplete image: %v", err)
			}
			if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "previous" {
				t.Fatal("incomplete image discovery replaced prior inventory")
			}
		})
	}
}

func TestLambdaImageRejectsEnvironmentAddedDuringRefresh(t *testing.T) {
	g := &LambdaGenerator{}
	if err := g.ParseFilters([]string{"Type=lambda_function;Name=package_type;Value=Image"}); err != nil {
		t.Fatal(err)
	}
	g.Resources = []terraformutils.Resource{terraformutils.NewResource("worker", "worker", "aws_lambda_function", "aws", map[string]string{
		"function_name": "worker", "package_type": "Image", "image_uri": "example.test/worker:v2", "role": "worker-role",
		"environment.0.variables.%": "1", "environment.0.variables.VALUE": "not-for-logs",
	}, nil, nil)}
	if err := g.PostConvertHook(); err == nil || !strings.Contains(err.Error(), "environment") || strings.Contains(err.Error(), "not-for-logs") {
		t.Fatalf("unsafe image refresh diagnostic: %v", err)
	}
}
