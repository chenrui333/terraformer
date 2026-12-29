// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3tables"
	s3tablestypes "github.com/aws/aws-sdk-go-v2/service/s3tables/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

const (
	s3TablesTableBucketResourceType       = "aws_s3tables_table_bucket"
	s3TablesNamespaceResourceType         = "aws_s3tables_namespace"
	s3TablesTableResourceType             = "aws_s3tables_table"
	s3TablesTableBucketPolicyResourceType = "aws_s3tables_table_bucket_policy"
	s3TablesTablePolicyResourceType       = "aws_s3tables_table_policy"
	s3TablesIDSeparator                   = ";"
)

var s3TablesAllowEmptyValues = []string{"tags."}

type S3TablesGenerator struct {
	AWSService
}

func (g *S3TablesGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}

	svc := (*s3tablesSDKReader)(s3tables.NewFromConfig(config))
	return g.loadTableBuckets(svc)
}

func (g *S3TablesGenerator) PostConvertHook() error {
	for i := range g.Resources {
		if g.Resources[i].InstanceInfo == nil {
			continue
		}
		if g.Resources[i].InstanceInfo.Type == s3TablesTableBucketPolicyResourceType ||
			g.Resources[i].InstanceInfo.Type == s3TablesTablePolicyResourceType {
			escapeS3TablesPolicy(g, &g.Resources[i])
		}
	}
	return nil
}

func (g *S3TablesGenerator) loadTableBuckets(svc *s3tablesSDKReader) error {
	paginator := s3tables.NewListTableBucketsPaginator(svc, &s3tables.ListTableBucketsInput{
		Type: s3tablestypes.TableBucketTypeCustomer,
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if s3TablesResourceNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, bucketSummary := range page.TableBuckets {
			tableBucketARN := StringValue(bucketSummary.Arn)
			if tableBucketARN == "" {
				continue
			}
			tableBucket, err := svc.GetTableBucket(context.TODO(), &s3tables.GetTableBucketInput{
				TableBucketARN: aws.String(tableBucketARN),
			})
			if s3TablesResourceNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if resource, ok := newS3TablesTableBucketResource(tableBucket); ok {
				g.Resources = append(g.Resources, resource)
			}
			if err := g.addTableBucketPolicy(svc, tableBucketARN); err != nil {
				return err
			}
			if err := g.loadNamespaces(svc, tableBucketARN); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *S3TablesGenerator) addTableBucketPolicy(svc *s3tablesSDKReader, tableBucketARN string) error {
	policy, ok, err := g.getTableBucketPolicy(svc, tableBucketARN)
	if err != nil || !ok {
		return err
	}
	if resource, ok := newS3TablesTableBucketPolicyResource(tableBucketARN, policy); ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *S3TablesGenerator) loadNamespaces(svc *s3tablesSDKReader, tableBucketARN string) error {
	if tableBucketARN == "" {
		return nil
	}
	paginator := s3tables.NewListNamespacesPaginator(svc, &s3tables.ListNamespacesInput{
		TableBucketARN: aws.String(tableBucketARN),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if s3TablesResourceNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, namespaceSummary := range page.Namespaces {
			namespace, ok := s3TablesNamespaceName(namespaceSummary.Namespace)
			if !ok {
				continue
			}
			namespaceOutput, err := svc.GetNamespace(context.TODO(), &s3tables.GetNamespaceInput{
				Namespace:      aws.String(namespace),
				TableBucketARN: aws.String(tableBucketARN),
			})
			if s3TablesResourceNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if resource, ok := newS3TablesNamespaceResource(tableBucketARN, namespaceOutput); ok {
				g.Resources = append(g.Resources, resource)
			}
			if err := g.loadTables(svc, tableBucketARN, namespace); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *S3TablesGenerator) loadTables(svc *s3tablesSDKReader, tableBucketARN, namespace string) error {
	if tableBucketARN == "" || namespace == "" {
		return nil
	}
	paginator := s3tables.NewListTablesPaginator(svc, &s3tables.ListTablesInput{
		Namespace:      aws.String(namespace),
		TableBucketARN: aws.String(tableBucketARN),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if s3TablesResourceNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, tableSummary := range page.Tables {
			tableName := StringValue(tableSummary.Name)
			if tableName == "" {
				continue
			}
			table, err := svc.GetTable(context.TODO(), &s3tables.GetTableInput{
				Name:           aws.String(tableName),
				Namespace:      aws.String(namespace),
				TableBucketARN: aws.String(tableBucketARN),
			})
			if s3TablesResourceNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if resource, ok := newS3TablesTableResource(tableBucketARN, table); ok {
				g.Resources = append(g.Resources, resource)
				if err := g.addTablePolicy(svc, tableBucketARN, namespace, tableName); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func newS3TablesTableBucketResource(tableBucket *s3tables.GetTableBucketOutput) (terraformutils.Resource, bool) {
	if !s3TablesTableBucketImportable(tableBucket) {
		return terraformutils.Resource{}, false
	}
	tableBucketARN := StringValue(tableBucket.Arn)
	name := StringValue(tableBucket.Name)
	if tableBucketARN == "" || name == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		tableBucketARN,
		s3TablesResourceName("table_bucket", name, tableBucketARN),
		s3TablesTableBucketResourceType,
		"aws",
		map[string]string{
			"arn":           tableBucketARN,
			"force_destroy": "false",
			"name":          name,
		},
		s3TablesAllowEmptyValues,
		map[string]interface{}{},
	)
	setS3TablesPreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3TablesNamespaceResource(tableBucketARN string, namespaceOutput *s3tables.GetNamespaceOutput) (terraformutils.Resource, bool) {
	if namespaceOutput == nil {
		return terraformutils.Resource{}, false
	}
	namespace, ok := s3TablesNamespaceName(namespaceOutput.Namespace)
	if !ok || tableBucketARN == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		s3TablesNamespaceImportID(tableBucketARN, namespace),
		s3TablesResourceName("namespace", tableBucketARN, namespace),
		s3TablesNamespaceResourceType,
		"aws",
		map[string]string{
			"namespace":        namespace,
			"table_bucket_arn": tableBucketARN,
		},
		s3TablesAllowEmptyValues,
		map[string]interface{}{},
	)
	setS3TablesPreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3TablesTableResource(tableBucketARN string, table *s3tables.GetTableOutput) (terraformutils.Resource, bool) {
	if !s3TablesTableImportable(table) {
		return terraformutils.Resource{}, false
	}
	name := StringValue(table.Name)
	namespace, ok := s3TablesNamespaceName(table.Namespace)
	tableARN := StringValue(table.TableARN)
	format := string(table.Format)
	if !ok || tableBucketARN == "" || name == "" || tableARN == "" || format == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		s3TablesTableImportID(tableBucketARN, namespace, name),
		s3TablesResourceName("table", tableBucketARN, namespace, name, tableARN),
		s3TablesTableResourceType,
		"aws",
		map[string]string{
			"arn":              tableARN,
			"format":           format,
			"name":             name,
			"namespace":        namespace,
			"table_bucket_arn": tableBucketARN,
		},
		s3TablesAllowEmptyValues,
		map[string]interface{}{},
	)
	setS3TablesPreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3TablesTableBucketPolicyResource(tableBucketARN, policy string) (terraformutils.Resource, bool) {
	if tableBucketARN == "" || policy == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		tableBucketARN,
		s3TablesResourceName("table_bucket_policy", tableBucketARN),
		s3TablesTableBucketPolicyResourceType,
		"aws",
		map[string]string{
			"resource_policy":  policy,
			"table_bucket_arn": tableBucketARN,
		},
		s3TablesAllowEmptyValues,
		map[string]interface{}{},
	)
	setS3TablesPreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3TablesTablePolicyResource(tableBucketARN, namespace, name, policy string) (terraformutils.Resource, bool) {
	if tableBucketARN == "" || namespace == "" || name == "" || policy == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		s3TablesTableImportID(tableBucketARN, namespace, name),
		s3TablesResourceName("table_policy", tableBucketARN, namespace, name),
		s3TablesTablePolicyResourceType,
		"aws",
		map[string]string{
			"name":             name,
			"namespace":        namespace,
			"resource_policy":  policy,
			"table_bucket_arn": tableBucketARN,
		},
		s3TablesAllowEmptyValues,
		map[string]interface{}{},
	)
	setS3TablesPreserveIDAfterRefresh(&resource)
	return resource, true
}

func (g *S3TablesGenerator) addTablePolicy(svc *s3tablesSDKReader, tableBucketARN, namespace, name string) error {
	policy, ok, err := g.getTablePolicy(svc, tableBucketARN, namespace, name)
	if err != nil || !ok {
		return err
	}
	if resource, ok := newS3TablesTablePolicyResource(tableBucketARN, namespace, name, policy); ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *S3TablesGenerator) getTableBucketPolicy(svc *s3tablesSDKReader, tableBucketARN string) (string, bool, error) {
	if tableBucketARN == "" {
		return "", false, nil
	}
	policyOutput, err := svc.GetTableBucketPolicy(context.TODO(), &s3tables.GetTableBucketPolicyInput{
		TableBucketARN: aws.String(tableBucketARN),
	})
	if s3TablesResourceNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, g.skipOptional(fmt.Sprintf("S3 Tables table bucket policy for %q", tableBucketARN), err, "aws_s3tables_table_bucket_policy")
	}
	if policyOutput == nil {
		return "", false, nil
	}
	policy := StringValue(policyOutput.ResourcePolicy)
	if policy == "" {
		return "", false, nil
	}
	return policy, true, nil
}

func (g *S3TablesGenerator) getTablePolicy(svc *s3tablesSDKReader, tableBucketARN, namespace, name string) (string, bool, error) {
	if tableBucketARN == "" || namespace == "" || name == "" {
		return "", false, nil
	}
	policyOutput, err := svc.GetTablePolicy(context.TODO(), &s3tables.GetTablePolicyInput{
		Name:           aws.String(name),
		Namespace:      aws.String(namespace),
		TableBucketARN: aws.String(tableBucketARN),
	})
	if s3TablesResourceNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, g.skipOptional(fmt.Sprintf("S3 Tables table policy for %q", s3TablesTableImportID(tableBucketARN, namespace, name)), err, "aws_s3tables_table_policy")
	}
	if policyOutput == nil {
		return "", false, nil
	}
	policy := StringValue(policyOutput.ResourcePolicy)
	if policy == "" {
		return "", false, nil
	}
	return policy, true, nil
}

func s3TablesNamespaceImportID(tableBucketARN, namespace string) string {
	return strings.Join([]string{tableBucketARN, namespace}, s3TablesIDSeparator)
}

func s3TablesTableImportID(tableBucketARN, namespace, name string) string {
	return strings.Join([]string{tableBucketARN, namespace, name}, s3TablesIDSeparator)
}

func s3TablesNamespaceName(parts []string) (string, bool) {
	if len(parts) != 1 || parts[0] == "" {
		return "", false
	}
	return parts[0], true
}

func s3TablesTableBucketImportable(tableBucket *s3tables.GetTableBucketOutput) bool {
	if tableBucket == nil {
		return false
	}
	return tableBucket.Type == "" || tableBucket.Type == s3tablestypes.TableBucketTypeCustomer
}

func s3TablesTableImportable(table *s3tables.GetTableOutput) bool {
	if table == nil {
		return false
	}
	if StringValue(table.ManagedByService) != "" {
		return false
	}
	return table.Type == "" || table.Type == s3tablestypes.TableTypeCustomer
}

func s3TablesResourceName(parts ...string) string {
	var name strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name.Len() > 0 {
			name.WriteString("_")
		}
		name.WriteString(strconv.Itoa(len(part)))
		name.WriteString("_")
		name.WriteString(part)
	}
	return name.String()
}

func s3TablesResourceNotFound(err error) bool {
	if err == nil {
		return false
	}
	var notFound *s3tablestypes.NotFoundException
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.ErrorCode() {
	case "NotFound",
		"NotFoundException",
		"NoSuchResource",
		"ResourceNotFoundException":
		return true
	default:
		return false
	}
}

func setS3TablesPreserveIDAfterRefresh(resource *terraformutils.Resource) {
	if resource == nil || resource.InstanceState == nil {
		return
	}
	if resource.InstanceState.Meta == nil {
		resource.InstanceState.Meta = map[string]interface{}{}
	}
	resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh] = true
}

// escapeS3TablesPolicy keeps the exact text, which the provider compares. A
// heredoc would add a line break.
func escapeS3TablesPolicy(g *S3TablesGenerator, resource *terraformutils.Resource) {
	if resource == nil || resource.Item == nil {
		return
	}
	policy, ok := resource.Item["resource_policy"].(string)
	if !ok || policy == "" {
		return
	}
	resource.Item["resource_policy"] = g.escapeAwsInterpolation(policy)
}
