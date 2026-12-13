// SPDX-License-Identifier: Apache-2.0
//
//nolint:gosec // lint triage: legacy provider/API/security baseline is tracked in #175.
package terraformoutput

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

func OutputHclFiles(resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool) error {
	return outputHclFiles(PrintFile, resources, provider, path, serviceName, isCompact, output, sort)
}

// StageHclFiles is for Generation.Render only. Publish syncs staged files
// before installing the recovery journal.
func StageHclFiles(resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool) error {
	return outputHclFiles(stageFile, resources, provider, path, serviceName, isCompact, output, sort)
}

func outputHclFiles(write func(string, []byte) error, resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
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
	if err := write(path+"/provider."+GetFileExtension(output), providerDataFile); err != nil {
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
		if !hclsyntax.ValidIdentifier(r.InstanceInfo.Type) || !hclsyntax.ValidIdentifier(r.ResourceName) {
			return fmt.Errorf("invalid Terraform resource address %q.%q", r.InstanceInfo.Type, r.ResourceName)
		}
		if r.Outputs == nil {
			// Standalone callers may only have resource types, not the original groups.
			if connections == nil {
				connections = provider.GetResourceConnections()
			}
			SetResourceOutputs(resources[i:i+1], r.ServiceName(), connections)
		}
		prefix := r.InstanceInfo.Type + "_" + r.ResourceName + "_"
		for name := range r.Outputs {
			if _, exists := outputsByResource[name]; exists {
				return fmt.Errorf("conflicting output key for %s.%s", r.InstanceInfo.Type, r.ResourceName)
			}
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
		if err := write(path+"/outputs."+GetFileExtension(output), outputsFile); err != nil {
			return err
		}
	}

	if isCompact {
		return printFile(write, resources, "resources", path, output, sort)
	}
	// Most services emit a single type. Render that slice directly instead
	// of copying every Resource through a growing per-type bucket.
	if len(resources) == 0 {
		return nil
	}
	render := func(typ string, rows []terraformutils.Resource) error {
		prefix, _, _ := strings.Cut(typ, "_")
		fileName := strings.ReplaceAll(typ, prefix+"_", "")
		if fileName == "" {
			return fmt.Errorf("empty generated filename for type %q", typ)
		}
		return printFile(write, rows, fileName, path, output, sort)
	}
	first := resources[0].InstanceInfo.Type
	i := 1
	for i < len(resources) && resources[i].InstanceInfo.Type == first {
		i++
	}
	if i == len(resources) {
		return render(first, resources)
	}
	counts := map[string]int{first: i}
	for ; i < len(resources); i++ {
		counts[resources[i].InstanceInfo.Type]++
	}
	groups := make(map[string][]terraformutils.Resource, len(counts))
	for typ, count := range counts {
		groups[typ] = make([]terraformutils.Resource, 0, count)
	}
	for i := range resources {
		typ := resources[i].InstanceInfo.Type
		groups[typ] = append(groups[typ], resources[i])
	}
	for typ, rows := range groups {
		if err := render(typ, rows); err != nil {
			return err
		}
	}
	return nil
}

func printFile(write func(string, []byte) error, v []terraformutils.Resource, fileName, path, output string, sort bool) error {
	for _, res := range v {
		if res.DataFiles == nil {
			continue
		}
		for fileName, content := range res.DataFiles {
			if !validDataName(fileName) {
				return fmt.Errorf("invalid generated data filename %q", fileName)
			}
			if err := os.MkdirAll(filepath.Join(path, "data"), 0o700); err != nil {
				return err
			}
			if err := write(filepath.Join(path, "data", fileName), content); err != nil {
				return err
			}
		}
	}

	tfFile, err := terraformutils.HclPrintResource(v, map[string]interface{}{}, output, sort)
	if err != nil {
		return err
	}
	return write(filepath.Join(path, fileName+"."+GetFileExtension(output)), tfFile)
}

func validDataName(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, `/\:`)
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

// PrintFile creates and syncs a file without overwriting an existing one.
func PrintFile(path string, data []byte) error {
	return writeFile(path, data, true)
}

func stageFile(path string, data []byte) error {
	// Windows FlushFileBuffers requires the original writable handle.
	return writeFile(path, data, runtime.GOOS == "windows")
}

func writeFile(path string, data []byte, syncNow bool) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if syncNow {
		err = errors.Join(err, f.Sync())
	}
	return errors.Join(err, f.Close())
}

func GetFileExtension(outputFormat string) string {
	if outputFormat == "json" {
		return "tf.json"
	}
	return "tf"
}
