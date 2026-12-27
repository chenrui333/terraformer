// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestLambdaAliasImportID(t *testing.T) {
	if got, want := lambdaAliasImportID("my-function", "prod"), "my-function/prod"; got != want {
		t.Fatalf("lambdaAliasImportID() = %q, want %q", got, want)
	}
}

func TestLambdaFunctionURLImportID(t *testing.T) {
	tests := []struct {
		name         string
		functionName string
		qualifier    string
		want         string
	}{
		{name: "unqualified", functionName: "my-function", want: "my-function"},
		{name: "qualified", functionName: "my-function", qualifier: "prod", want: "my-function/prod"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lambdaFunctionURLImportID(tt.functionName, tt.qualifier); got != tt.want {
				t.Fatalf("lambdaFunctionURLImportID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLambdaProvisionedConcurrencyConfigImportID(t *testing.T) {
	if got, want := lambdaProvisionedConcurrencyConfigImportID("my-function", "prod"), "my-function,prod"; got != want {
		t.Fatalf("lambdaProvisionedConcurrencyConfigImportID() = %q, want %q", got, want)
	}
}

func TestLambdaFunctionRecursionConfigImportID(t *testing.T) {
	if got, want := lambdaFunctionRecursionConfigImportID("my-function"), "my-function"; got != want {
		t.Fatalf("lambdaFunctionRecursionConfigImportID() = %q, want %q", got, want)
	}
}

func TestLambdaRuntimeManagementConfigImportID(t *testing.T) {
	tests := []struct {
		name         string
		functionName string
		qualifier    string
		want         string
	}{
		{name: "unqualified", functionName: "my-function", want: "my-function,$LATEST"},
		{name: "qualified version", functionName: "my-function", qualifier: "1", want: "my-function,1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lambdaRuntimeManagementConfigImportID(tt.functionName, tt.qualifier); got != tt.want {
				t.Fatalf("lambdaRuntimeManagementConfigImportID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLambdaRuntimeManagementConfigQualifier(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    string
		wantOK  bool
	}{
		{name: "published version", version: "1", want: "1", wantOK: true},
		{name: "latest version", version: "$LATEST"},
		{name: "empty version"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := lambdaRuntimeManagementConfigQualifier(lambdatypes.FunctionConfiguration{
				Version: aws.String(tt.version),
			})
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("lambdaRuntimeManagementConfigQualifier() = %q, %t, want %q, %t", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestLambdaRuntimeManagementConfigStateQualifier(t *testing.T) {
	if got := lambdaRuntimeManagementConfigStateQualifier(""); got != "$LATEST" {
		t.Fatalf("lambdaRuntimeManagementConfigStateQualifier() = %q, want $LATEST", got)
	}
	if got := lambdaRuntimeManagementConfigStateQualifier("1"); got != "1" {
		t.Fatalf("lambdaRuntimeManagementConfigStateQualifier() = %q, want 1", got)
	}
}

func TestLambdaEventSourceMappingAttributes(t *testing.T) {
	tests := []struct {
		name           string
		functionARN    string
		eventSourceARN string
		want           map[string]string
	}{
		{
			name:           "managed event source",
			functionARN:    "arn:aws:lambda:us-east-1:123456789012:function:consumer",
			eventSourceARN: "arn:aws:sqs:us-east-1:123456789012:queue",
			want: map[string]string{
				"event_source_arn": "arn:aws:sqs:us-east-1:123456789012:queue",
				"function_name":    "arn:aws:lambda:us-east-1:123456789012:function:consumer",
			},
		},
		{
			name:        "self managed event source",
			functionARN: "arn:aws:lambda:us-east-1:123456789012:function:consumer",
			want: map[string]string{
				"function_name": "arn:aws:lambda:us-east-1:123456789012:function:consumer",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lambdaEventSourceMappingAttributes(tt.functionARN, tt.eventSourceARN)
			if len(got) != len(tt.want) {
				t.Fatalf("lambdaEventSourceMappingAttributes() = %#v, want %#v", got, tt.want)
			}
			for key, want := range tt.want {
				if got[key] != want {
					t.Fatalf("lambdaEventSourceMappingAttributes()[%q] = %q, want %q", key, got[key], want)
				}
			}
		})
	}
}

func TestLambdaQualifierFromFunctionARN(t *testing.T) {
	const arn = "arn:aws:lambda:us-east-1:123456789012:function:my-function"
	parent := lambdaFunctionReference{name: "my-function", arn: arn}
	for _, tc := range []struct {
		input, want string
		ok          bool
	}{
		{arn, "", true}, {arn + ":prod", "prod", true}, {arn + ":42", "42", true},
		{arn + "-other:prod", "", false}, {arn + ":", "", false},
		{strings.Replace(arn, "us-east-1", "us-west-2", 1), "", false},
		{"my-function:prod", "", false},
	} {
		if got, ok := parent.qualifier(tc.input); ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("qualifier(%q) = %q, %t; want %q, %t", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLambdaResourceName(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "joins parts", parts: []string{"function", "alias"}, want: "function_alias"},
		{name: "omits empty parts", parts: []string{"", "function", "", "url"}, want: "function_url"},
		{name: "empty", parts: []string{"", ""}, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lambdaResourceName(tt.parts...); got != tt.want {
				t.Fatalf("lambdaResourceName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewLambdaFunctionRecursionConfigResource(t *testing.T) {
	resource, ok := newLambdaFunctionRecursionConfigResource("my-function", &lambda.GetFunctionRecursionConfigOutput{
		RecursiveLoop: lambdatypes.RecursiveLoopTerminate,
	})
	if !ok {
		t.Fatal("newLambdaFunctionRecursionConfigResource() ok = false, want true")
	}
	if resource.InstanceInfo.Type != lambdaFunctionRecursionConfigResourceType {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, lambdaFunctionRecursionConfigResourceType)
	}
	if resource.InstanceState.ID != "my-function" {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, "my-function")
	}
	wantName := terraformutils.TfSanitize(lambdaResourceNameWithLengths("function_recursion_config", "my-function"))
	if resource.ResourceName != wantName {
		t.Fatalf("resource name = %q, want %q", resource.ResourceName, wantName)
	}
	wantAttributes := map[string]string{
		"function_name":  "my-function",
		"recursive_loop": "Terminate",
	}
	for key, want := range wantAttributes {
		if got := resource.InstanceState.Attributes[key]; got != want {
			t.Fatalf("attribute %q = %q, want %q", key, got, want)
		}
	}
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, resource)
	if _, ok := newLambdaFunctionRecursionConfigResource("", &lambda.GetFunctionRecursionConfigOutput{
		RecursiveLoop: lambdatypes.RecursiveLoopTerminate,
	}); ok {
		t.Fatal("newLambdaFunctionRecursionConfigResource() ok = true for empty function name, want false")
	}
	if _, ok := newLambdaFunctionRecursionConfigResource("my-function", nil); ok {
		t.Fatal("newLambdaFunctionRecursionConfigResource() ok = true for nil config, want false")
	}
	if _, ok := newLambdaFunctionRecursionConfigResource("my-function", &lambda.GetFunctionRecursionConfigOutput{}); ok {
		t.Fatal("newLambdaFunctionRecursionConfigResource() ok = true for empty recursive_loop, want false")
	}
}

func TestNewLambdaRuntimeManagementConfigResource(t *testing.T) {
	resource, ok := newLambdaRuntimeManagementConfigResource("my-function", "", &lambda.GetRuntimeManagementConfigOutput{
		RuntimeVersionArn: aws.String("arn:aws:lambda:us-east-1::runtime:abcd"),
		UpdateRuntimeOn:   lambdatypes.UpdateRuntimeOnManual,
	})
	if !ok {
		t.Fatal("newLambdaRuntimeManagementConfigResource() ok = false, want true")
	}
	if resource.InstanceInfo.Type != lambdaRuntimeManagementConfigResourceType {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, lambdaRuntimeManagementConfigResourceType)
	}
	if resource.InstanceState.ID != "my-function,$LATEST" {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, "my-function,$LATEST")
	}
	wantName := terraformutils.TfSanitize(lambdaResourceNameWithLengths("runtime_management_config", "my-function", ""))
	if resource.ResourceName != wantName {
		t.Fatalf("resource name = %q, want %q", resource.ResourceName, wantName)
	}
	wantAttributes := map[string]string{
		"function_name":       "my-function",
		"qualifier":           "$LATEST",
		"runtime_version_arn": "arn:aws:lambda:us-east-1::runtime:abcd",
		"update_runtime_on":   "Manual",
	}
	for key, want := range wantAttributes {
		if got := resource.InstanceState.Attributes[key]; got != want {
			t.Fatalf("attribute %q = %q, want %q", key, got, want)
		}
	}
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, resource)
	qualifiedResource, ok := newLambdaRuntimeManagementConfigResource("my-function", "1", &lambda.GetRuntimeManagementConfigOutput{
		UpdateRuntimeOn: lambdatypes.UpdateRuntimeOnAuto,
	})
	if !ok {
		t.Fatal("newLambdaRuntimeManagementConfigResource() ok = false for qualified version, want true")
	}
	if qualifiedResource.InstanceState.ID != "my-function,1" {
		t.Fatalf("qualified resource ID = %q, want %q", qualifiedResource.InstanceState.ID, "my-function,1")
	}
	if got := qualifiedResource.InstanceState.Attributes["qualifier"]; got != "1" {
		t.Fatalf("qualified resource qualifier = %q, want %q", got, "1")
	}
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, qualifiedResource)
	if _, ok := newLambdaRuntimeManagementConfigResource("", "", &lambda.GetRuntimeManagementConfigOutput{
		UpdateRuntimeOn: lambdatypes.UpdateRuntimeOnAuto,
	}); ok {
		t.Fatal("newLambdaRuntimeManagementConfigResource() ok = true for empty function name, want false")
	}
	if _, ok := newLambdaRuntimeManagementConfigResource("my-function", "", nil); ok {
		t.Fatal("newLambdaRuntimeManagementConfigResource() ok = true for nil config, want false")
	}
}

func TestLambdaResourceNameWithLengthsAvoidsSanitizedCollisions(t *testing.T) {
	tests := []struct {
		name   string
		first  []string
		second []string
	}{
		{name: "separator boundary", first: []string{"runtime_management_config", "a_b", "c"}, second: []string{"runtime_management_config", "a", "b_c"}},
		{name: "slash encoding", first: []string{"runtime_management_config", "a/b", "c"}, second: []string{"runtime_management_config", "a-002F-b", "c"}},
		{name: "qualifier separator encoding", first: []string{"runtime_management_config", "function:prod"}, second: []string{"runtime_management_config", "function-003A-prod"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := terraformutils.TfSanitize(lambdaResourceNameWithLengths(tt.first...))
			second := terraformutils.TfSanitize(lambdaResourceNameWithLengths(tt.second...))
			if first == second {
				t.Fatalf("lambdaResourceNameWithLengths() generated duplicate sanitized names %q", first)
			}
		})
	}
}

func TestLambdaResourceNotFound(t *testing.T) {
	if !lambdaResourceNotFound(&lambdatypes.ResourceNotFoundException{}) {
		t.Fatal("lambdaResourceNotFound() = false for ResourceNotFoundException, want true")
	}
	if lambdaResourceNotFound(errors.New("boom")) {
		t.Fatal("lambdaResourceNotFound() = true for generic error, want false")
	}
	if lambdaResourceNotFound(nil) {
		t.Fatal("lambdaResourceNotFound() = true for nil, want false")
	}
}

func lambdaTestReader(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) *lambdaSDKReader {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		handle(w, r)
	}))
	t.Cleanup(server.Close)
	return (*lambdaSDKReader)(lambda.NewFromConfig(aws.Config{
		Region:           "us-west-2",
		Credentials:      credentials.NewStaticCredentialsProvider("test", "test", ""),
		HTTPClient:       server.Client(),
		RetryMaxAttempts: 1,
		BaseEndpoint:     aws.String(server.URL),
	}))
}

func TestLambdaChildFiltersScopeFunctionReads(t *testing.T) {
	const base = "arn:aws:lambda:us-west-2:123456789012:function:"
	const functions = "/2015-03-31/functions"
	const events = "/2019-09-25/functions"
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case functions:
			fmt.Fprintf(w, `{"Functions":[{"FunctionName":"other","FunctionArn":"%sother"}],"NextMarker":"more"}`, base)
		case functions + "?Marker=more":
			fmt.Fprintf(w, `{"Functions":[{"FunctionName":"worker","FunctionArn":"%sworker"},{"FunctionName":"worker2","FunctionArn":"%sworker2"}]}`, base, base)
		case functions + "/worker/aliases":
			fmt.Fprint(w, `{"Aliases":[{"Name":"prod"}]}`)
		case events + "/worker2/event-invoke-config/list":
			fmt.Fprintf(w, `{"FunctionEventInvokeConfigs":[{"FunctionArn":"%sworker2:prod"},{"FunctionArn":"%sworker2:dev"}]}`, base, base)
		default:
			t.Errorf("read outside the selected function: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"__type":"AccessDeniedException"}`)
		}
	})
	for _, alias := range []string{"Type=aws_lambda_alias;Name=function_name;Value=worker", "lambda_alias=worker/prod"} {
		t.Run(alias, func(t *testing.T) {
			g := &LambdaGenerator{}
			if err := g.ParseFilters([]string{alias, "lambda_function_event_invoke_config='" + base + "worker2:prod'"}); err != nil {
				t.Fatal(err)
			}
			if err := g.discoverLambda(reader); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			g.PostRefreshCleanup()
			want := map[string]string{"aws_lambda_alias": "worker/prod", "aws_lambda_function_event_invoke_config": base + "worker2:prod"}
			for _, r := range g.Resources {
				if want[r.InstanceInfo.Type] != r.InstanceState.ID {
					t.Fatalf("unexpected %s %s", r.InstanceInfo.Type, r.InstanceState.ID)
				}
				delete(want, r.InstanceInfo.Type)
			}
			if len(want) != 0 {
				t.Fatalf("missing children: %v", want)
			}
		})
	}
}

func TestLambdaRuntimeFilterSkipsUnselectedVersions(t *testing.T) {
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/2015-03-31/functions":
			fmt.Fprint(w, `{"Functions":[{"FunctionName":"other","FunctionArn":"arn:aws:lambda:us-west-2:123456789012:function:other"},{"FunctionName":"worker","FunctionArn":"arn:aws:lambda:us-west-2:123456789012:function:worker"}]}`)
		case "/2021-07-20/functions/worker/runtime-management-config?Qualifier=3":
			fmt.Fprint(w, `{"UpdateRuntimeOn":"Auto"}`)
		default:
			t.Errorf("unexpected read: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"__type":"AccessDeniedException"}`)
		}
	})
	for _, tc := range []struct {
		filters []string
		want    int
	}{
		{[]string{"lambda_runtime_management_config=worker,3"}, 1},
		{[]string{"lambda_runtime_management_config=worker,3:worker,4", "lambda_runtime_management_config=worker,3"}, 1},
		{[]string{"lambda_runtime_management_config=worker,4", "lambda_runtime_management_config=worker,5"}, 0},
	} {
		g := &LambdaGenerator{}
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		if err := g.discoverLambda(reader); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		if len(g.Resources) != tc.want || (tc.want != 0 && g.Resources[0].InstanceState.ID != "worker,3") {
			t.Fatalf("wrong runtime inventory for %v: %+v", tc.filters, g.Resources)
		}
	}
}

func TestLambdaDiscoveryRejectsIncompletePages(t *testing.T) {
	for _, tc := range []struct {
		name, failure, want string
		status              int
	}{
		{"denied", `{"__type":"AccessDeniedException"}`, "AccessDeniedException", http.StatusForbidden},
		{"repeated marker", `{"NextMarker":"next"}`, "repeated continuation token", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				switch {
				case calls == 1 && r.URL.Path == "/2015-03-31/functions":
					fmt.Fprint(w, `{"Functions":[{"FunctionName":"worker","FunctionArn":"arn:aws:lambda:us-west-2:123456789012:function:worker"}]}`)
				case calls == 2 && r.URL.Path == "/2015-03-31/functions/worker/aliases":
					fmt.Fprint(w, `{"Aliases":[{"Name":"prod"}],"NextMarker":"next"}`)
				case calls == 3 && r.URL.Query().Get("Marker") == "next":
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.failure)
				default:
					t.Errorf("unexpected request: %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			g := &LambdaGenerator{}
			if err := g.ParseFilters([]string{"Type=aws_lambda_alias;Name=name;Value=prod"}); err != nil {
				t.Fatal(err)
			}
			if err := g.discoverLambda(reader); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("discovery error = %v; want %q", err, tc.want)
			}
			if len(g.Resources) != 0 {
				t.Fatal("published first page after child discovery failed")
			}
		})
	}
}

func TestLambdaPermissionIdentityAndOwnership(t *testing.T) {
	const base = "arn:aws:lambda:us-west-2:123456789012:function:"
	const functions = "/2015-03-31/functions"
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == functions {
			fmt.Fprintf(w, `{"Functions":[{"FunctionName":"one","FunctionArn":"%sone"},{"FunctionName":"two","FunctionArn":"%stwo"}]}`, base, base)
			return
		}
		for _, target := range []string{"one:prod", "one:dev", "two:prod", "two:dev"} {
			name, qualifier, _ := strings.Cut(target, ":")
			if r.URL.Path != functions+"/"+base+name+"/policy" || r.URL.Query().Get("Qualifier") != qualifier {
				continue
			}
			statement := `{"Sid":"grant","Principal":{"Service":"s3.amazonaws.com"},"Effect":"Allow","Action":"lambda:InvokeFunction","Resource":"` + base + target + `"}`
			policy := `{"Statement":[` + statement + `,` + strings.Replace(statement, `"grant"`, `"other"`, 1) + `]}`
			fmt.Fprintf(w, `{"Policy":%q}`, policy)
			return
		}
		t.Errorf("unexpected policy read: %s", r.URL)
		w.WriteHeader(http.StatusBadRequest)
	})
	g := &LambdaGenerator{}
	if err := g.ParseFilters([]string{"lambda_permission=grant", "Type=aws_lambda_permission;Name=qualifier;Value=prod:dev"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discoverLambda(reader); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	g.PostRefreshCleanup()
	want := map[string]bool{"one:prod/grant": true, "one:dev/grant": true, "two:prod/grant": true, "two:dev/grant": true}
	addresses := map[string]bool{}
	for _, r := range g.Resources {
		state := r.InstanceState
		id := strings.TrimPrefix(state.Attributes["function_name"], base) + ":" + state.Attributes["qualifier"] + "/" + state.ID
		if !want[id] || state.Meta["import_id"] != id || addresses[r.InstanceInfo.Id] {
			t.Fatalf("wrong or duplicate grant: %s at %s", id, r.InstanceInfo.Id)
		}
		delete(want, id)
		addresses[r.InstanceInfo.Id] = true
	}
	if len(want) > 0 {
		t.Fatalf("lost function-scoped grants: %v", want)
	}
}

func TestLambdaPermissionURLGrantOwnership(t *testing.T) {
	const arn = "arn:aws:lambda:us-west-2:123456789012:function:consumer"
	for _, tc := range []struct{ sid, action, operator, key, value string }{
		{"FunctionURLAllowPublicAccess", "lambda:InvokeFunctionUrl", "StringEquals", "lambda:FunctionUrlAuthType", "NONE"},
		{"FunctionURLAllowInvokeAction", "lambda:InvokeFunction", "Bool", "lambda:InvokedViaFunctionUrl", "true"},
	} {
		s := map[string]any{"Sid": tc.sid, "Principal": "*", "Effect": "Allow", "Action": tc.action, "Resource": arn}
		if !lambdaPermissionSupported(s, arn) {
			t.Errorf("standalone %s grant was dropped based on statement ID alone", tc.sid)
		}
		s["Condition"] = map[string]any{tc.operator: map[string]any{tc.key: tc.value}}
		if lambdaPermissionSupported(s, arn) {
			t.Errorf("URL-owned grant %s would be imported twice", tc.sid)
		}
		s["Sid"] = "custom"
		if !lambdaPermissionSupported(s, arn) {
			t.Errorf("custom %s grant with URL condition was dropped", tc.action)
		}
	}
}

func TestLambdaPermissionSkipsLossyGrants(t *testing.T) {
	const arn = "arn:aws:lambda:us-west-2:123456789012:function:consumer"
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
	}{
		{"deny", func(s map[string]any) { s["Effect"] = "Deny" }},
		{"other function", func(s map[string]any) { s["Resource"] = arn + ":prod" }},
		{"multiple principals", func(s map[string]any) { s["Principal"] = map[string]any{"AWS": []string{"a", "b"}} }},
		{"credential", func(s map[string]any) {
			s["Condition"] = map[string]any{"StringEquals": map[string]any{"lambda:EventSourceToken": "not-exportable"}}
		}},
		{"unsupported operator", func(s map[string]any) {
			s["Condition"] = map[string]any{"StringNotEquals": map[string]any{"AWS:SourceAccount": "123456789012"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			statement := map[string]any{"Sid": "grant", "Principal": "*", "Effect": "Allow", "Action": "lambda:InvokeFunction", "Resource": arn}
			tc.edit(statement)
			if lambdaPermissionSupported(statement, arn) {
				t.Fatal("grant would be misrepresented as a standalone permission")
			}
		})
	}
}

func TestLambdaEnvironmentWithoutVariables(t *testing.T) {
	variables := map[string]any{"STAGE": "prod"}
	for name, environment := range map[string]any{
		"empty block": []any{map[string]any{}}, "null block": []any{nil}, "no block": []any{}, "empty variables": []any{map[string]any{"variables": map[string]any{}}},
		"variables": []any{map[string]any{"variables": variables}},
	} {
		r := terraformutils.NewResource("name", "name", "aws_lambda_function", "aws", nil, nil, nil)
		r.Item = map[string]any{"function_name": "name", "environment": environment}
		g := &LambdaGenerator{}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		blocks, _ := r.Item["environment"].([]any)
		if name != "variables" && len(blocks) != 0 {
			t.Errorf("%s: wrote an environment without variables: %v", name, blocks)
		}
		if name == "variables" && !reflect.DeepEqual(blocks, []any{map[string]any{"variables": []map[string]any{variables}}}) {
			t.Errorf("lost the variables: %v", blocks)
		}
	}
}

func TestLambdaMappingOmitsOnlyInvalidStreamDefaults(t *testing.T) {
	for _, tc := range []struct{ age, factor string }{{"0", "0"}, {"-1", "1"}, {"120", "4"}} {
		g := &LambdaGenerator{}
		r := terraformutils.NewResource("uuid", "uuid", "aws_lambda_event_source_mapping", "aws", map[string]string{
			"maximum_record_age_in_seconds": tc.age, "parallelization_factor": tc.factor,
		}, nil, nil)
		r.Item = map[string]any{"maximum_record_age_in_seconds": tc.age, "parallelization_factor": tc.factor,
			"maximum_retry_attempts": "0", "enabled": "false", "tags_all": map[string]any{"owner": "team"}}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if r.Item["enabled"] != "false" || r.Item["maximum_retry_attempts"] != "0" || r.Item["tags_all"] != nil {
			t.Fatalf("lost delivery options or configured computed tags: %v", r.Item)
		}
		for key, value := range r.InstanceState.Attributes {
			if (value == "0" && r.Item[key] != nil) || (value != "0" && r.Item[key] != value) {
				t.Fatalf("wrong projection for %s=%s: %v", key, value, r.Item)
			}
		}
	}
}

func TestLambdaMappingDiscoveryScopeAndState(t *testing.T) {
	const source = "arn:aws:sqs:us-west-2:123456789012:queue"
	const target = "arn:aws:lambda:us-west-2:123456789012:function:worker:prod"
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2015-03-31/event-source-mappings" || r.URL.Query().Get("FunctionName") != target ||
			r.URL.Query().Get("EventSourceArn") != source {
			t.Errorf("unexpected mapping scan: %s", r.URL)
		}
		fmt.Fprint(w, `{"EventSourceMappings":[`)
		for _, status := range []string{"Deleting", "Updating", "Enabling", "Disabling", "Enabled", "Disabled"} {
			fmt.Fprintf(w, `{"UUID":%q,"State":%q,"FunctionArn":%q,"EventSourceArn":%q},`, status, status, target, source)
		}
		fmt.Fprintf(w, `{"UUID":"no-source","State":"Enabled","FunctionArn":%q}]}`, target)
	})
	g := &LambdaGenerator{}
	if err := g.ParseFilters([]string{"Type=lambda_event_source_mapping;Name=function_name;Value='" + target + "'",
		"Type=lambda_event_source_mapping;Name=event_source_arn;Value='" + source + "'"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discoverLambda(reader); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "Enabled" || g.Resources[1].InstanceState.ID != "Disabled" {
		t.Fatalf("wrong stable mapping inventory: %+v", g.Resources)
	}
}

func TestLambdaLayerPermissionDiscovery(t *testing.T) {
	const layers = "/2018-10-31/layers"
	const versions = layers + "/utils/versions"
	const arn = "arn:aws:lambda:us-west-2:123456789012:layer:utils"
	reader := lambdaTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case layers:
			fmt.Fprint(w, `{"Layers":[{"LayerName":"unrelated"},{"LayerName":"gone"}],"NextMarker":"layers2"}`)
		case layers + "/gone/versions":
			w.Header().Set("x-amzn-ErrorType", "ResourceNotFoundException")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"gone"}`)
		case layers + "?Marker=layers2":
			fmt.Fprint(w, `{"Layers":[{"LayerName":"utils"}]}`)
		case versions:
			fmt.Fprintf(w, `{"LayerVersions":[{"Version":3,"LayerVersionArn":"%s:3"}],"NextMarker":"versions2"}`, arn)
		case versions + "?Marker=versions2":
			fmt.Fprintf(w, `{"LayerVersions":[{"Version":2,"LayerVersionArn":"%s:2"}]}`, arn)
		case versions + "/2/policy":
			policy := `{"Statement":[{"Sid":"org","Effect":"Allow","Action":"lambda:GetLayerVersion","Resource":"` + arn + `:2","Principal":"*","Condition":{"StringEquals":{"aws:PrincipalOrgID":"o-abcdefghij"}}}]}`
			fmt.Fprintf(w, `{"Policy":%q}`, policy)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	g := &LambdaGenerator{}
	if err := g.ParseFilters([]string{"lambda_layer_version_permission=utils,2:gone,1"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discoverLambda(reader); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	if len(g.Resources) != 1 || g.Resources[0].InstanceInfo.Type != "aws_lambda_layer_version_permission" {
		t.Fatalf("unexpected layer inventory: %#v", g.Resources)
	}
	state := g.Resources[0].InstanceState
	if state.ID != "utils,2" || state.Attributes["statement_id"] != "org" || state.Attributes["organization_id"] != "o-abcdefghij" ||
		state.Attributes["layer_name"] != "utils" || state.Attributes["version_number"] != "2" || state.Attributes["principal"] != "*" {
		t.Fatalf("unexpected permission state: %#v", state)
	}
}

func TestLambdaLayerPermissionGuard(t *testing.T) {
	const arn = "arn:aws:lambda:us-west-2:123456789012:layer:utils:1"
	const statement = `{"Sid":"share","Effect":"Allow","Action":"lambda:GetLayerVersion","Resource":"` + arn + `","Principal":{"AWS":"arn:aws:iam::210987654321:root"}}`
	for _, tc := range []struct {
		name, statements, want string
	}{
		{"account", statement, "210987654321"},
		{"multiple", statement + "," + strings.Replace(statement, "share", "second", 1), ""},
		{"role", strings.Replace(statement, ":root", ":role/worker", 1), ""},
		{"wrong version", strings.Replace(statement, "utils:1", "utils:2", 1), ""},
		{"multiple principals", strings.Replace(statement, `"AWS":`, `"Service":"example.com","AWS":`, 1), ""},
		{"deny", strings.Replace(statement, `"Allow"`, `"Deny"`, 1), ""},
		{"other condition", strings.Replace(statement, `"Sid":`, `"Condition":{"StringEquals":{"aws:SourceAccount":"210987654321"}},"Sid":`, 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs, err := lambdaLayerPermissionAttributes(`{"Statement":[`+tc.statements+`]}`, arn)
			if err != nil || attrs["principal"] != tc.want || (tc.want == "" && attrs != nil) {
				t.Fatalf("attributes = %#v, error = %v; want principal %q", attrs, err, tc.want)
			}
		})
	}
	if _, err := lambdaLayerPermissionAttributes(`{"Statement":`, arn); err == nil {
		t.Fatal("malformed policy silently skipped")
	}
}
