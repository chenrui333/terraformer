// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentyun/cos-go-sdk-v5"
)

type CosGenerator struct {
	TencentCloudService
}

func (g *CosGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	requestURL := fmt.Sprintf("https://cos.%s.myqcloud.com", region)
	u, err := url.Parse(requestURL)
	if err != nil {
		return fmt.Errorf("parse Tencent COS service URL: %w", err)
	}
	uri := &cos.BaseURL{ServiceURL: u}
	client := cos.NewClient(uri, &http.Client{
		Transport: &cos.AuthorizationTransport{
			SecretID:     credential.SecretId,
			SecretKey:    credential.SecretKey,
			SessionToken: credential.Token,
		},
	})

	buckets, err := listCosBuckets(context.Background(), client)
	if err != nil {
		return err
	}

	for _, bucket := range buckets {
		resource := terraformutils.NewResource(
			bucket.Name,
			bucket.Name,
			"tencentcloud_cos_bucket",
			"tencentcloud",
			map[string]string{
				"acl": "private",
			},
			[]string{},
			map[string]interface{}{},
		)
		g.Resources = append(g.Resources, resource)
	}

	return nil
}

func listCosBuckets(ctx context.Context, client *cos.Client) ([]cos.Bucket, error) {
	var buckets []cos.Bucket
	options := &cos.ServiceGetOptions{}
	for {
		page, _, err := client.Service.Get(ctx, options)
		if err != nil {
			return nil, err
		}
		buckets = append(buckets, page.Buckets...)
		if !page.IsTruncated {
			return buckets, nil
		}
		if page.NextMarker == "" || page.NextMarker == options.Marker {
			return nil, errors.New("tencentcloud: incomplete COS bucket list: the marker did not advance")
		}
		options.Marker = page.NextMarker
	}
}

func (g *CosGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type == "tencentcloud_cos_bucket" {
			if _, ok := resource.Item["lifecycle_rules"]; ok {
				lifecycleRules := resource.Item["lifecycle_rules"].([]interface{})
				for i := range lifecycleRules {
					rule := lifecycleRules[i].(map[string]interface{})
					if _, ok := rule["filter_prefix"]; !ok {
						rule["filter_prefix"] = ""
						lifecycleRules[i] = rule
					}
				}
			}
		}
	}
	return nil
}
