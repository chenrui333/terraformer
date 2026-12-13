// SPDX-License-Identifier: Apache-2.0

//nolint:gosec,staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"strings"
	"text/template"
)

const pathForGenerateFiles = "/providers/gcp/"
const serviceTemplate = `
// SPDX-License-Identifier: Apache-2.0

// AUTO-GENERATED CODE. DO NOT EDIT.
package gcp

import (
	"context"
	"fmt"
	{{ if .byZone  }}"strings"{{end}}

	"github.com/chenrui333/terraformer/terraformutils"

	"google.golang.org/api/compute/v1"
)

var {{.resource}}AllowEmptyValues = []string{"{{join .allowEmptyValues "\",\"" }}"}

var {{.resource}}AdditionalFields = map[string]interface{}{
	{{ range $key,$value := .additionalFields}}
	"{{$key}}":			"{{$value}}",{{end}}
}

type {{.titleResourceName}}Generator struct {
	GCPService
}

// Run on {{.resource}}List and create for each TerraformResource
func (g {{.titleResourceName}}Generator) createResources(ctx context.Context, {{.resource}}List *compute.{{.titleResourceName}}ListCall{{ if .byZone  }}, zone string{{end}}) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	if err := {{.resource}}List.Pages(ctx, func(page *compute.{{.responseName}}) error {
		for _, obj := range page.Items {
			resources = append(resources, terraformutils.NewResource(
				{{ if .idWithZone  }}zone+"/"+obj.Name,{{else}}obj.Name,{{end}}
				{{ if .idWithZone  }}zone+"/"+obj.Name,{{else}}obj.Name,{{end}}
				"{{.terraformName}}",
				g.ProviderName,
				map[string]string{
					"name":    obj.Name,
					"project": g.GetArgs()["project"].(string),
					{{ if .needRegion}}"region":  g.GetArgs()["region"].(compute.Region).Name,{{end}}
					{{ if .byZone  }}"zone":    zone,{{end}}
					{{ range $key, $value := .additionalFieldsForRefresh}}
					"{{$key}}":			"{{$value}}",{{end}}
				},
				{{.resource}}AllowEmptyValues,
				{{.resource}}AdditionalFields,
			))
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list {{.resource}}: %w", err)
	}
	return resources, nil
}

// Generate TerraformResources from GCP API,
// from each {{.resource}} create 1 TerraformResource
// Need {{.resource}} name as ID for terraform resource
func (g *{{.titleResourceName}}Generator) InitResources() error {
	ctx := context.Background()
	{{if .byZone}}g.Resources = nil
	computeService, err := newComputeService(ctx){{else}}computeService, err := compute.NewService(ctx){{end}}
	if err != nil {
		return err
	}
	{{ if .byZone  }}
	var inventory []terraformutils.Resource
	for _, zoneLink := range g.GetArgs()["region"].(compute.Region).Zones {
		t := strings.Split(zoneLink, "/")
		zone := t[len(t)-1]
		{{.resource}}List := computeService.{{.titleResourceName}}.List(g.GetArgs()["project"].(string), zone)
		resources, err := g.createResources(ctx, {{.resource}}List, zone)
		if err != nil {
			return err
		}
		inventory = append(inventory, resources...)
	}
	g.Resources = inventory
	{{else}}
		{{.resource}}List := computeService.{{.titleResourceName}}.List({{.parameterOrder}})
		resources, err := g.createResources(ctx, {{.resource}}List)
		if err != nil {
			return err
		}
		g.Resources = resources
	{{end}}

	return nil

}

`
const computeTemplate = `
// SPDX-License-Identifier: Apache-2.0

// AUTO-GENERATED CODE. DO NOT EDIT.
package gcp

import (
	"github.com/chenrui333/terraformer/terraformutils"
)

func computeServiceFactories() map[string]func() terraformutils.ServiceGenerator {
	return map[string]func() terraformutils.ServiceGenerator{
		{{- range $key, $value := .services }}
		"{{$key}}": func() terraformutils.ServiceGenerator { return &{{title $key}}Generator{} },{{ end }}
	}
}

`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	computeAPIData, err := os.ReadFile(os.Getenv("GOPATH") + "/src/google.golang.org/api/compute/v1/compute-api.json") // TODO delete this hack
	if err != nil {
		return fmt.Errorf("read compute API data: %w", err)
	}
	computeAPI := map[string]interface{}{}
	if err := json.Unmarshal(computeAPIData, &computeAPI); err != nil {
		return fmt.Errorf("unmarshal compute API data: %w", err)
	}
	funcMap := template.FuncMap{
		"title":   strings.Title,
		"toLower": strings.ToLower,
		"join":    strings.Join,
	}
	rootPath, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	currentPath := rootPath + pathForGenerateFiles
	if err := os.MkdirAll(currentPath, os.ModePerm); err != nil {
		return fmt.Errorf("create generated GCP directory: %w", err)
	}
	for resource, v := range computeAPI["resources"].(map[string]interface{}) {
		if _, exist := terraformResources[resource]; !exist {
			continue
		}
		if value, exist := v.(map[string]interface{})["methods"].(map[string]interface{})["list"]; exist {
			parameters := []string{}
			for _, param := range value.(map[string]interface{})["parameterOrder"].([]interface{}) {
				switch param.(string) {
				case "region":
					parameters = append(parameters, `g.GetArgs()["region"].(compute.Region).Name`)
				case "project":
					parameters = append(parameters, `g.GetArgs()["project"].(string)`)
				case "zone":
					parameters = append(parameters, `g.GetArgs()["zone"].(string)`)
				}
			}
			parameterOrder := strings.Join(parameters, ", ")
			var tpl bytes.Buffer
			t, err := template.New("resource.go").Funcs(funcMap).Parse(serviceTemplate)
			if err != nil {
				return fmt.Errorf("parse %s template: %w", resource, err)
			}
			err = t.Execute(&tpl, map[string]interface{}{
				"titleResourceName":          strings.Title(resource),
				"resource":                   resource,
				"responseName":               value.(map[string]interface{})["response"].(map[string]interface{})["$ref"].(string),
				"terraformName":              terraformResources[resource].getTerraformName(),
				"additionalFields":           terraformResources[resource].getAdditionalFields(),
				"additionalFieldsForRefresh": terraformResources[resource].getAdditionalFieldsForRefresh(),
				"allowEmptyValues":           terraformResources[resource].getAllowEmptyValues(),
				"needRegion":                 terraformResources[resource].ifNeedRegion(),
				"resourcePackageName":        resource,
				"parameterOrder":             parameterOrder,
				"byZone":                     terraformResources[resource].ifNeedZone(strings.Contains(parameterOrder, "zone")),
				"idWithZone":                 terraformResources[resource].ifIDWithZone(strings.Contains(parameterOrder, "zone")),
			})
			if err != nil {
				return fmt.Errorf("execute %s template: %w", resource, err)
			}
			code, err := codeFormat(tpl.Bytes())
			if err != nil {
				return fmt.Errorf("format %s generated code: %w", resource, err)
			}
			if err := os.WriteFile(currentPath+"/"+resource+"_gen.go", code, os.ModePerm); err != nil {
				return fmt.Errorf("write %s generated code: %w", resource, err)
			}
		}
	}
	var tpl bytes.Buffer
	t, err := template.New("compute.go").Funcs(funcMap).Parse(computeTemplate)
	if err != nil {
		return fmt.Errorf("parse compute services template: %w", err)
	}
	err = t.Execute(&tpl, map[string]interface{}{
		"services": terraformResources,
	})
	if err != nil {
		return fmt.Errorf("execute compute services template: %w", err)
	}
	code, err := codeFormat(tpl.Bytes())
	if err != nil {
		return fmt.Errorf("format compute services code: %w", err)
	}
	if err := os.WriteFile(rootPath+pathForGenerateFiles+"compute.go", code, os.ModePerm); err != nil {
		return fmt.Errorf("write compute services code: %w", err)
	}
	return nil
}

func codeFormat(src []byte) ([]byte, error) {
	return format.Source(src)
}
