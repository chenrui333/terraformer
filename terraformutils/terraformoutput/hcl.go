// SPDX-License-Identifier: Apache-2.0
//
//nolint:gosec // lint triage: legacy provider/API/security baseline is tracked in #175.
package terraformoutput

import (
	"os"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

func OutputHclFiles(resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}

	providerConfig := map[string]interface{}{
		"source": terraformutils.ProviderSource(provider.GetName()),
	}
	if version := providerwrapper.GetProviderVersion(provider.GetName()); version != "" {
		providerConfig["version"] = version
	}

	if providerWithSource, ok := provider.(terraformutils.ProviderWithSource); ok {
		providerConfig["source"] = providerWithSource.GetSource()
	}

	// create provider file
	providerData := provider.GetProviderData()
	providerData["terraform"] = map[string]interface{}{
		"required_providers": []map[string]interface{}{{
			provider.GetName(): providerConfig,
		}},
	}

	providerDataFile, err := terraformutils.Print(providerData, map[string]struct{}{}, output, sort)
	if err != nil {
		return err
	}
	if err := PrintFile(path+"/provider."+GetFileExtension(output), providerDataFile); err != nil {
		return err
	}

	// Merged imports prepare outputs before flattening the service groups.
	if serviceName != "" {
		SetResourceOutputs(resources, serviceName, provider.GetResourceConnections())
	}
	outputsByResource := map[string]map[string]interface{}{}
	var connections map[string]map[string][]string
	for i := range resources {
		r := &resources[i]
		if r.Outputs == nil {
			// Standalone callers may only have resource types, not the original groups.
			if connections == nil {
				connections = provider.GetResourceConnections()
			}
			SetResourceOutputs(resources[i:i+1], r.ServiceName(), connections)
		}
		prefix := r.InstanceInfo.Type + "_" + r.ResourceName + "_"
		for name := range r.Outputs {
			key := strings.TrimPrefix(name, prefix)
			outputsByResource[name] = map[string]interface{}{
				"value": "${" + r.InstanceInfo.Type + "." + r.ResourceName + "." + key + "}",
			}
		}
	}
	if len(outputsByResource) > 0 {
		outputs := map[string]interface{}{"output": outputsByResource}
		outputsFile, err := terraformutils.Print(outputs, map[string]struct{}{}, output, sort)
		if err != nil {
			return err
		}
		if err := PrintFile(path+"/outputs."+GetFileExtension(output), outputsFile); err != nil {
			return err
		}
	}

	// group by resource by type
	typeOfServices := map[string][]terraformutils.Resource{}
	for _, r := range resources {
		typeOfServices[r.InstanceInfo.Type] = append(typeOfServices[r.InstanceInfo.Type], r)
	}
	if isCompact {
		err := printFile(resources, "resources", path, output, sort)
		if err != nil {
			return err
		}
	} else {
		for k, v := range typeOfServices {
			fileName := strings.ReplaceAll(k, strings.Split(k, "_")[0]+"_", "")
			err := printFile(v, fileName, path, output, sort)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func printFile(v []terraformutils.Resource, fileName, path, output string, sort bool) error {
	for _, res := range v {
		if res.DataFiles == nil {
			continue
		}
		for fileName, content := range res.DataFiles {
			if err := os.MkdirAll(path+"/data/", 0o755); err != nil {
				return err
			}
			err := os.WriteFile(path+"/data/"+fileName, content, 0o644)
			if err != nil {
				return err
			}
		}
	}

	tfFile, err := terraformutils.HclPrintResource(v, map[string]interface{}{}, output, sort)
	if err != nil {
		return err
	}
	err = os.WriteFile(path+"/"+fileName+"."+GetFileExtension(output), tfFile, 0o644)
	if err != nil {
		return err
	}

	return nil
}

// SetResourceOutputs resolves the same target attributes as ConnectServices.
// Only attributes present in refreshed state can be referenced by the configuration.
func SetResourceOutputs(resources []terraformutils.Resource, service string, connections map[string]map[string][]string) {
	keys := map[string]struct{}{}
	for _, targets := range connections {
		pairs := targets[service]
		if len(pairs)%2 != 0 {
			continue
		}
		for i := 1; i < len(pairs); i += 2 {
			// The default ID output below already resolves both through GetIDKey.
			if pairs[i] != "id" && pairs[i] != "self_link" {
				keys[pairs[i]] = struct{}{}
			}
		}
	}
	for i := range resources {
		r := &resources[i]
		r.Outputs = make(map[string]*tfcompat.OutputState)
		if r.InstanceInfo.Type == "kubernetes_manifest" {
			continue
		}
		add := func(key string) {
			value, ok := r.InstanceState.Attributes[key]
			if !ok {
				return
			}
			name := r.InstanceInfo.Type + "_" + r.ResourceName + "_" + key
			r.Outputs[name] = &tfcompat.OutputState{Type: "string", Value: value}
		}
		add(r.GetIDKey())
		for key := range keys {
			add(key)
		}
	}
}

func PrintFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

func GetFileExtension(outputFormat string) string {
	if outputFormat == "json" {
		return "tf.json"
	}
	return "tf"
}
