//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	testLambda  = "arn:aws:lambda:us-east-1:123456789012:"
	testWorker  = testLambda + "function:worker"
	testMapping = "12345678-1234-4234-8234-12345678900"
)

func lambdaDenied() (*http.Response, error) {
	resp, err := discoveryXML(403, `{"message":"private-response"}`)
	resp.Header.Set("X-Amzn-ErrorType", "AccessDeniedException")
	return resp, err
}

// The last digit keeps mappings distinct. Every row carries the response
// fields that can hold a secret or an internal address.
func testMappingRow(digit, body string) string {
	return `{"UUID":"` + testMapping + digit + `","EventSourceMappingArn":"` + testLambda + `event-source-mapping:` + testMapping + digit + `","StateTransitionReason":"private-response","LastProcessingResult":"private-response",` +
		`"FilterCriteria":{"Filters":[{"Pattern":"private-response"}]},"FilterCriteriaError":{"Message":"private-response"},` +
		`"SourceAccessConfigurations":[{"Type":"BASIC_AUTH","URI":"arn:aws:secretsmanager:us-east-1:123456789012:secret:private-response"}],"Topics":["private-response"],"Queues":["private-response"],` + body + `}`
}

func TestInventoryEventSourceMappings(t *testing.T) {
	const queue = "arn:aws:sqs:eu-west-1:222222222222:jobs"
	const failed = "arn:aws:sqs:us-east-1:123456789012:failed"
	const topic = "arn:aws:sns:us-east-1:123456789012:failed"
	const stream = "arn:aws:kinesis:us-east-1:123456789012:stream/clicks"
	c := computeFixture(t, "aws_lambda_event_source_mapping", func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || strings.TrimSuffix(r.URL.Path, "/") != "/2015-03-31/event-source-mappings" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("Marker") == "" {
			return discoveryXML(200, `{"EventSourceMappings":[`+
				testMappingRow("0", `"State":"Enabled","FunctionArn":"`+testWorker+`:prod","EventSourceArn":"`+queue+`","BatchSize":10,"ScalingConfig":{"MaximumConcurrency":3}`)+`,`+
				testMappingRow("1", `"State":"Disabled","FunctionArn":"`+testWorker+`","EventSourceArn":"`+stream+`/consumer/fast:1700000000","DestinationConfig":{"OnFailure":{"Destination":"`+failed+`"}}`)+`],"NextMarker":"more"}`)
		}
		return discoveryXML(200, `{"EventSourceMappings":[`+
			testMappingRow("2", `"State":"Enabled","FunctionArn":"`+testWorker+`:7","EventSourceArn":"arn:aws:dynamodb:us-east-1:123456789012:table/orders/stream/2026-01-01T00:00:00.000","DestinationConfig":{"OnFailure":{"Destination":"`+topic+`"}}`)+`,`+
			testMappingRow("3", `"State":"Updating","FunctionArn":"`+testWorker+`","SelfManagedEventSource":{"Endpoints":{"KAFKA_BOOTSTRAP_SERVERS":["private-response:9092"]}},"SelfManagedKafkaEventSourceConfig":{"ConsumerGroupId":"private-response","SchemaRegistryConfig":{"SchemaRegistryURI":"https://private-response"}},"DestinationConfig":{"OnFailure":{"Destination":"kafka://private-response"}}`)+`,`+
			testMappingRow("4", `"State":"Enabled","FunctionArn":"`+testWorker+`","EventSourceArn":"arn:aws:kafka:us-east-1:123456789012:cluster/events/`+testMapping+`4-2","DestinationConfig":{"OnFailure":{"Destination":"arn:aws:s3:::private-response"}}`)+`]}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 5 {
		t.Fatalf("unexpected mappings: %+v", c)
	}
	function := inventory.Link{Relation: "function", Type: "aws_lambda_function", ID: "worker"}
	for i, want := range []struct {
		source, qualifier, ownership string
		links                        []inventory.Link
	}{
		{"sqs", "prod", "account", []inventory.Link{
			{Relation: "alias", Type: "aws_lambda_alias", ID: testWorker + ":prod"},
			{Relation: "event-source", Type: "aws_sqs_queue", ID: queue, Account: "222222222222", Region: "eu-west-1"}, function}},
		{"kinesis", inventory.NotSet, "account", []inventory.Link{
			{Relation: "event-source", Type: "aws_kinesis_stream", ID: stream, Account: "123456789012", Region: "us-east-1"},
			{Relation: "failure-destination", Type: "aws_sqs_queue", ID: failed, Account: "123456789012", Region: "us-east-1"}, function}},
		// A version is not an alias.
		{"dynamodb", "7", "account", []inventory.Link{
			{Relation: "event-source", Type: "aws_dynamodb_table", ID: "orders", Account: "123456789012", Region: "us-east-1"},
			{Relation: "failure-destination", Type: "aws_sns_topic", ID: topic, Account: "123456789012", Region: "us-east-1"}, function}},
		{"self-managed-kafka", inventory.NotSet, "unknown", []inventory.Link{function}},
		// The ARN does not tell a provisioned cluster from a serverless one.
		{"msk", inventory.NotSet, "account", []inventory.Link{function}},
	} {
		r := c.Resources[i]
		if r.Ownership != want.ownership || !slices.Equal(r.Links, want.links) {
			t.Errorf("%s: %+v", want.source, r)
		}
		checkOptional(t, r, map[string]string{"event_source": want.source, "function_qualifier": want.qualifier})
	}
}

func TestInventoryEventSourceMappingsPartialReads(t *testing.T) {
	const target = `"State":"Enabled","FunctionArn":"` + testWorker + `"`
	const sqs = target + `,"EventSourceArn":"arn:aws:sqs:us-east-1:123456789012:jobs"`
	good := testMappingRow("0", sqs)
	page := func(rows ...string) string { return `{"EventSourceMappings":[` + strings.Join(rows, ",") + `]}` }
	for _, tc := range []struct {
		name, first, second string
		want                string
		rows                int
	}{
		{"denied", "", "", inventory.Denied, 0},
		{"missing list", `{}`, "", inventory.Incomplete, 0},
		{"later page denied", strings.TrimSuffix(page(good), "}") + `,"NextMarker":"more"}`, "", inventory.Incomplete, 1},
		{"later page denied after an empty one", `{"EventSourceMappings":[],"NextMarker":"more"}`, "", inventory.Incomplete, 0},
		{"repeated marker", strings.TrimSuffix(page(good), "}") + `,"NextMarker":"more"}`, `{"EventSourceMappings":[],"NextMarker":"more"}`, inventory.Incomplete, 1},
		{"repeated mapping", page(good, good), "", inventory.Incomplete, 1},
		{"function in another account", page(strings.ReplaceAll(good, "123456789012:function", "222222222222:function"), testMappingRow("1", sqs)), "", inventory.Incomplete, 1},
		{"no source", page(testMappingRow("0", target)), "", inventory.Incomplete, 1},
		{"malformed source", page(testMappingRow("0", target+`,"EventSourceArn":"private-response"`)), "", inventory.Incomplete, 1},
		{"malformed stream", page(testMappingRow("0", target+`,"EventSourceArn":"arn:aws:kinesis:us-east-1:123456789012:private-response"`)), "", inventory.Incomplete, 1},
		{"malformed destination", page(testMappingRow("0", sqs+`,"DestinationConfig":{"OnFailure":{"Destination":"private-response"}}`)), "", inventory.Incomplete, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := computeFixture(t, "aws_lambda_event_source_mapping", func(r *http.Request) (*http.Response, error) {
				body := tc.first
				if r.URL.Query().Get("Marker") != "" {
					body = tc.second
				}
				if body == "" {
					return lambdaDenied()
				}
				return discoveryXML(200, body)
			})
			if c.Status != tc.want || len(c.Resources) != tc.rows {
				t.Fatalf("unexpected collection: %+v", c)
			}
		})
	}
}

func TestInventoryEventSourceMappingFields(t *testing.T) {
	const kind = "aws_lambda_event_source_mapping"
	const none = inventory.NotSet
	type fields = map[string]string
	const target = `"FunctionArn":"` + testWorker + `"`
	const kinesis = target + `,"EventSourceArn":"arn:aws:kinesis:us-east-1:123456789012:stream/clicks"`
	const sqs = `"EventSourceArn":"arn:aws:sqs:us-east-1:123456789012:jobs"`
	checkFieldRows(t, kind, []fieldRow{
		{kinesis + `,"State":"Enabled","BatchSize":100,"MaximumBatchingWindowInSeconds":0,"MaximumRetryAttempts":-1,"MaximumRecordAgeInSeconds":-1,"BisectBatchOnFunctionError":false,"ParallelizationFactor":1,"TumblingWindowInSeconds":0,"FunctionResponseTypes":[],"StartingPosition":"LATEST"`,
			fields{"state": "Enabled", "event_source": "kinesis", "function_qualifier": none, "batch_size": "100", "maximum_batching_window_in_seconds": "0", "maximum_retry_attempts": "-1", "maximum_record_age_in_seconds": "-1",
				"bisect_batch_on_function_error": "false", "parallelization_factor": "1", "tumbling_window_in_seconds": "0", "maximum_concurrency": none, "function_response_types": none, "starting_position": "LATEST"}},
		{`"FunctionArn":"` + testWorker + `:prod",` + sqs + `,"State":"Disabled","BatchSize":10,"MaximumBatchingWindowInSeconds":5,"ScalingConfig":{"MaximumConcurrency":3},"FunctionResponseTypes":["ReportBatchItemFailures"]`,
			fields{"state": "Disabled", "event_source": "sqs", "function_qualifier": "prod", "batch_size": "10", "maximum_batching_window_in_seconds": "5", "maximum_retry_attempts": none, "maximum_record_age_in_seconds": none,
				"bisect_batch_on_function_error": none, "parallelization_factor": none, "tumbling_window_in_seconds": none, "maximum_concurrency": "3", "function_response_types": "ReportBatchItemFailures", "starting_position": none}},
		// A cleared limit is reported. An omitted one is not evidence.
		{target + `,` + sqs + `,"ScalingConfig":{}`, fields{"maximum_concurrency": none}},
		{target + `,` + sqs, fields{"state": "", "batch_size": "", "maximum_batching_window_in_seconds": "", "maximum_concurrency": "", "function_response_types": ""}},
		{kinesis, fields{"maximum_retry_attempts": "", "maximum_record_age_in_seconds": "", "bisect_batch_on_function_error": "", "parallelization_factor": "", "tumbling_window_in_seconds": "", "starting_position": ""}},
		{target + `,"EventSourceArn":"arn:aws:kafka:us-east-1:123456789012:cluster/events/uuid"`, fields{"event_source": "msk", "parallelization_factor": none, "maximum_retry_attempts": "", "starting_position": ""}},
		{target + `,"EventSourceArn":"arn:aws:rds:us-east-1:123456789012:cluster:docs"`, fields{"event_source": "documentdb", "function_response_types": none, "starting_position": ""}},
		{target + `,"EventSourceArn":"arn:aws:mq:us-east-1:123456789012:broker:orders:b-1"`, fields{"event_source": "mq", "starting_position": none}},
		// Nothing is known about the settings of a source added later.
		{target + `,"EventSourceArn":"arn:aws:future:us-east-1:123456789012:thing"`, fields{"event_source": "", "maximum_retry_attempts": "", "parallelization_factor": "", "maximum_concurrency": ""}},
	}, func(body string) inventory.Collection {
		return computeFixture(t, kind, func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, `{"EventSourceMappings":[`+testMappingRow("0", body)+`]}`)
		})
	})
}

// lambdaConfig answers a function name query. AWS Config can return more than
// the projection asked for, so every row includes an environment variable.
func lambdaConfig(t *testing.T, r *http.Request, next string, names ...string) (*http.Response, error) {
	t.Helper()
	var req struct{ Expression string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Fatal(err)
	}
	selected, _, _ := strings.Cut(req.Expression, " WHERE ")
	if selected != "SELECT arn, configuration.functionName" {
		t.Fatalf("unexpected Config projection %q", req.Expression)
	}
	rows := make([]string, 0, len(names))
	for _, name := range names {
		rows = append(rows, `{"arn":"`+testLambda+`function:`+name+`","configuration":{"functionName":"`+name+`","environment":{"variables":{"TOKEN":"private-response"}}}}`)
	}
	data, err := json.Marshal(map[string]any{"Results": rows, "NextToken": next})
	if err != nil {
		t.Fatal(err)
	}
	return discoveryXML(200, string(data))
}

// lambdaCount answers a count of the functions in the account and region.
func lambdaCount(r *http.Request, functions string) (*http.Response, bool, error) {
	if r.URL.Path != "/2016-08-19/account-settings" {
		return nil, false, nil
	}
	if functions == "" {
		resp, err := lambdaDenied()
		return resp, true, err
	}
	resp, err := discoveryXML(200, `{"AccountUsage":{`+functions+`}}`)
	return resp, true, err
}

func isConfigQuery(r *http.Request) bool {
	return strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".SelectResourceConfig")
}

func TestInventoryLambdaAliases(t *testing.T) {
	configs := 0
	c := computeFixture(t, "aws_lambda_alias", func(r *http.Request) (*http.Response, error) {
		if isConfigQuery(r) {
			configs++
			if configs == 1 {
				return lambdaConfig(t, r, "more", "deleted", "worker")
			}
			return lambdaConfig(t, r, "", "plain")
		}
		if resp, ok, err := lambdaCount(r, `"FunctionCount":3`); ok {
			return resp, err
		}
		switch r.URL.Path {
		case "/2015-03-31/functions/deleted/aliases":
			resp, err := discoveryXML(404, `{"Message":"private-response"}`)
			resp.Header.Set("X-Amzn-ErrorType", "ResourceNotFoundException")
			return resp, err
		case "/2015-03-31/functions/worker/aliases":
			if r.URL.Query().Get("Marker") == "" {
				return discoveryXML(200, `{"Aliases":[{"AliasArn":"`+testWorker+`:canary","Name":"canary","FunctionVersion":"7","Description":"private-response","RevisionId":"private-response","RoutingConfig":{"AdditionalVersionWeights":{"8":0.05}}}],"NextMarker":"more"}`)
			}
			return discoveryXML(200, `{"Aliases":[{"AliasArn":"`+testWorker+`:prod","Name":"prod","FunctionVersion":"$LATEST","RoutingConfig":{"AdditionalVersionWeights":{}}}]}`)
		case "/2015-03-31/functions/plain/aliases":
			return discoveryXML(200, `{"Aliases":[{"AliasArn":"`+testLambda+`function:plain:prod","Name":"prod","FunctionVersion":"1"}]}`)
		}
		// In particular, never list functions: that returns their variables.
		t.Fatalf("unexpected request %s", r.URL.Path)
		return nil, nil
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 3 {
		t.Fatalf("unexpected aliases: %+v", c)
	}
	for i, want := range []struct{ id, importID, version, weights string }{
		{testLambda + "function:plain:prod", "plain/prod", "1", ""},
		{testWorker + ":canary", "worker/canary", "7", "8=0.05"},
		{testWorker + ":prod", "worker/prod", "$LATEST", inventory.NotSet},
	} {
		r := c.Resources[i]
		// State records the ARN, but import takes the function and the name.
		if r.ID != want.id || len(r.Links) != 1 || r.Links[0].Type != "aws_lambda_function" || lambdaAliasImportID(r.Links[0].ID, r.Name) != want.importID || r.Ownership != "account" {
			t.Errorf("unexpected alias: %+v", r)
		}
		checkOptional(t, r, map[string]string{"function_version": want.version, "additional_version_weights": want.weights})
	}
}

func TestInventoryFunctionURLs(t *testing.T) {
	c := computeFixture(t, "aws_lambda_function_url", func(r *http.Request) (*http.Response, error) {
		if isConfigQuery(r) {
			return lambdaConfig(t, r, "", "worker")
		}
		if resp, ok, err := lambdaCount(r, `"FunctionCount":1`); ok {
			return resp, err
		}
		if r.URL.Path != "/2021-10-31/functions/worker/urls" {
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		if r.URL.Query().Get("Marker") == "" {
			return discoveryXML(200, `{"FunctionUrlConfigs":[{"FunctionArn":"`+testWorker+`","FunctionUrl":"https://private-response.lambda-url.us-east-1.on.aws/","AuthType":"NONE","InvokeMode":"RESPONSE_STREAM","Cors":{"AllowOrigins":["https://private-response"]}}],"NextMarker":"more"}`)
		}
		return discoveryXML(200, `{"FunctionUrlConfigs":[{"FunctionArn":"`+testWorker+`:prod","FunctionUrl":"https://private-response.lambda-url.us-east-1.on.aws/","AuthType":"AWS_IAM","Cors":{}},{"FunctionArn":"`+testWorker+`:test","AuthType":"AWS_IAM","InvokeMode":"BUFFERED"}]}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 3 {
		t.Fatalf("unexpected URLs: %+v", c)
	}
	function := inventory.Link{Relation: "function", Type: "aws_lambda_function", ID: "worker"}
	for i, want := range []struct {
		id     string
		links  []inventory.Link
		fields map[string]string
	}{
		{"worker", []inventory.Link{function}, map[string]string{"authorization_type": "NONE", "invoke_mode": "RESPONSE_STREAM", "cors_configured": "true"}},
		{"worker/prod", []inventory.Link{{Relation: "alias", Type: "aws_lambda_alias", ID: testWorker + ":prod"}, function}, map[string]string{"authorization_type": "AWS_IAM", "invoke_mode": "", "cors_configured": "false"}},
		{"worker/test", []inventory.Link{{Relation: "alias", Type: "aws_lambda_alias", ID: testWorker + ":test"}, function}, map[string]string{"invoke_mode": "BUFFERED", "cors_configured": ""}},
	} {
		r := c.Resources[i]
		if r.ID != want.id || !slices.Equal(r.Links, want.links) {
			t.Errorf("unexpected URL: %+v", r)
		}
		checkOptional(t, r, want.fields)
	}
}

// Function names come from AWS Config, which can miss functions. Only a count
// from Lambda that equals the functions it answered for makes a collection
// complete.
func TestInventoryLambdaChildrenCoverage(t *testing.T) {
	for kind, child := range map[string]struct{ path, list, row string }{
		"aws_lambda_alias":        {"/aliases", "Aliases", `{"AliasArn":"` + testWorker + `:prod","Name":"prod","FunctionVersion":"1"}`},
		"aws_lambda_function_url": {"/urls", "FunctionUrlConfigs", `{"FunctionArn":"` + testWorker + `:prod","AuthType":"AWS_IAM"}`},
	} {
		const one, none = `"FunctionCount":1`, `"FunctionCount":0`
		row, children := `[`+child.row+`]`, `{"Results":["worker"]}`
		for _, tc := range []struct {
			name, results, later, body string
			before, after              string // an empty count is denied
			want                       string
			rows                       int
		}{
			{"Config denied", "", "", "", none, none, inventory.Denied, 0},
			{"no results", `{}`, "", "", none, none, inventory.Incomplete, 0},
			{"later Config page denied", `{"Results":[],"NextToken":"more"}`, "", "", none, none, inventory.Incomplete, 0},
			{"later Config page has no results", `{"Results":["worker"],"NextToken":"more"}`, `{}`, row, one, one, inventory.Incomplete, 1},
			{"malformed function", `{"Results":["{}"]}`, "", "", none, none, inventory.Incomplete, 0},
			{"child read denied", children, "", "", one, one, inventory.Incomplete, 0},
			{"repeated child", children, "", `[` + child.row + `,` + child.row + `]`, one, one, inventory.Incomplete, 1},
			{"child of another function", children, "", `[` + strings.ReplaceAll(child.row, ":worker", ":other") + `]`, one, one, inventory.Incomplete, 0},

			{"every function read", children, "", row, one, one, inventory.Complete, 1},
			{"function without children", children, "", `[]`, one, one, inventory.Complete, 0},
			{"no functions", `{"Results":[]}`, "", "", none, none, inventory.Complete, 0},
			{"unrecorded function", children, "", row, `"FunctionCount":2`, `"FunctionCount":2`, inventory.Incomplete, 1},
			{"nothing recorded", `{"Results":[]}`, "", "", one, one, inventory.Incomplete, 0},
			{"function created during the scan", children, "", row, one, `"FunctionCount":2`, inventory.Incomplete, 1},
			{"deleted function hides a new one", `{"Results":["worker"]}`, "", "missing", one, one, inventory.Incomplete, 0},
			{"count denied", children, "", row, "", "", inventory.Incomplete, 1},
			{"later count denied", children, "", row, one, "", inventory.Incomplete, 1},
			{"count omitted", `{"Results":[]}`, "", "", `"TotalCodeSize":0`, `"TotalCodeSize":0`, inventory.Incomplete, 0},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				queries, counts := 0, 0
				c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/2016-08-19/account-settings" {
						counts++
						count := tc.before
						if counts > 1 {
							count = tc.after
						}
						resp, _, err := lambdaCount(r, count)
						return resp, err
					}
					if !isConfigQuery(r) {
						if !strings.HasSuffix(r.URL.Path, "/functions/worker"+child.path) {
							t.Fatalf("unexpected request %s", r.URL.Path)
						}
						if tc.body == "" {
							return lambdaDenied()
						}
						if tc.body == "missing" {
							resp, err := discoveryXML(404, `{"Message":"private-response"}`)
							resp.Header.Set("X-Amzn-ErrorType", "ResourceNotFoundException")
							return resp, err
						}
						return discoveryXML(200, `{"`+child.list+`":`+tc.body+`}`)
					}
					queries++
					body := tc.results
					if queries > 1 {
						body = tc.later
					}
					if body == "" {
						return discoveryXML(400, `{"__type":"AccessDeniedException","message":"private-response"}`)
					}
					row, err := json.Marshal(`{"arn":"` + testWorker + `","configuration":{"functionName":"worker"}}`)
					if err != nil {
						t.Fatal(err)
					}
					return discoveryXML(200, strings.Replace(body, `"worker"`, string(row), 1))
				})
				if c.Status != tc.want || len(c.Resources) != tc.rows {
					t.Fatalf("unexpected collection: %+v", c)
				}
				if c.Status == inventory.Denied && c.Permission != "config:SelectResourceConfig" {
					t.Errorf("wrong permission %q", c.Permission)
				}
			})
		}
	}
}

// A comparison skips incomplete coverage. It must report the gap, neither an
// absent alias nor an aligned one.
func TestInventoryLambdaChildrenCompare(t *testing.T) {
	const alias = `{"AliasArn":"` + testWorker + `:prod","Name":"prod","FunctionVersion":"1"}`
	count := `"FunctionCount":2`
	scan := func(body string) inventory.Snapshot {
		c := computeFixture(t, "aws_lambda_alias", func(r *http.Request) (*http.Response, error) {
			if isConfigQuery(r) {
				return lambdaConfig(t, r, "", "worker")
			}
			if resp, ok, err := lambdaCount(r, count); ok {
				return resp, err
			}
			return discoveryXML(200, `{"Aliases":[`+body+`]}`)
		})
		return inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: "us-east-1", Collections: []inventory.Collection{c}}
	}
	for _, other := range []string{"", alias, strings.Replace(alias, `"1"`, `"2"`, 1)} {
		report, err := comparison.CompareSnapshots(scan(alias), scan(other), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Findings) != 1 || report.Findings[0].Kind != "unknown" || report.Findings[0].Field != "coverage" || report.Migration[0].Readiness != "incomplete" {
			t.Errorf("unexpected findings: %+v", report.Findings)
		}
	}

	// With every function read, settings compare normally. A missing alias stays
	// unknown, because the count can hide a function that replaced another.
	count = `"FunctionCount":1`
	for other, want := range map[string]string{"": "", alias: "aligned", strings.Replace(alias, `"1"`, `"2"`, 1): "function_version"} {
		report, err := comparison.CompareSnapshots(scan(alias), scan(other), nil)
		if err != nil {
			t.Fatal(err)
		}
		// The scan does not include the function that the alias links to.
		findings := slices.DeleteFunc(report.Findings, func(f comparison.Finding) bool { return f.Field == "dependencies" })
		if want == "aligned" && len(findings) != 0 || want != "aligned" && !slices.ContainsFunc(findings, func(f comparison.Finding) bool {
			return f.Kind == "drift" && f.Field == want || want == "" && f.Kind == "unknown" && f.Field == "presence"
		}) {
			t.Errorf("%q: unexpected findings: %+v", want, report.Findings)
		}
	}
}
