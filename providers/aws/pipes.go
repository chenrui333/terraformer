// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/pipes"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var pipesAllowEmptyValues = []string{"tags."}

type PipesGenerator struct {
	AWSService
}

func (g *PipesGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := pipes.NewFromConfig(config)

	return g.loadPipes(svc)
}

func (g *PipesGenerator) loadPipes(svc *pipes.Client) error {
	seen := awsPageTokens{}
	p := pipes.NewListPipesPaginator(svc, &pipes.ListPipesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListPipes", page.NextToken, false); err != nil {
			return err
		}
		for _, pipe := range page.Pipes {
			if resource, ok := newPipesPipeResource(StringValue(pipe.Name)); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newPipesPipeResource(pipeName string) (terraformutils.Resource, bool) {
	if pipeName == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewSimpleResource(
		pipeName,
		pipeName,
		"aws_pipes_pipe",
		"aws",
		pipesAllowEmptyValues)
	// Provider read derives a prefix from generated names, but accepts only name.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource, true
}

// ListPipes omits enrichment and target parameters, so a credential passed as
// an HTTP parameter is visible only after refresh.
func (g *PipesGenerator) PostRefreshCleanup() {
	// Filters go first, so that a skip counts only what the user selected.
	g.AWSService.PostRefreshCleanup()
	g.Resources = slices.DeleteFunc(g.Resources, func(r terraformutils.Resource) bool {
		for key := range r.InstanceState.Attributes {
			_, name, ok := strings.Cut(key, ".http_parameters.0.")
			if !ok {
				continue
			}
			if _, name, ok = strings.Cut(name, "."); ok && httpParameterMayBeSecret(name) {
				log.Printf("skipping aws_pipes_pipe %s: HTTP parameters may contain a credential", r.InstanceState.ID)
				g.CountSkipped(importreport.ReasonCredential, "aws_pipes_pipe", r.InstanceState.ID)
				return true
			}
		}
		return false
	})
}

// Input templates are opaque bodies that can contain template markers.
func (g *PipesGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
