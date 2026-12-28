// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/chenrui333/terraformer/internal/sorting"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

func OutputHclFiles(resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool) error {
	return outputHclFiles(syncedFile, resources, provider, path, serviceName, isCompact, output, sort, providerwrapper.GetProviderVersion(provider.GetName()))
}

// StageHclFiles is for Generation.Render only. Publish syncs staged files
// before installing the recovery journal. The version constraint comes from
// providerwrapper.Constraint.
func StageHclFiles(resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool, version string) error {
	return outputHclFiles(stageFile, resources, provider, path, serviceName, isCompact, output, sort, version)
}

// A fileCreator makes a new file and passes it to render.
type fileCreator func(path string, render func(io.Writer) error) error

func (c fileCreator) write(path string, data []byte) error {
	return c(path, func(dst io.Writer) error {
		_, err := dst.Write(data)
		return err
	})
}

func outputHclFiles(create fileCreator, resources []terraformutils.Resource, provider terraformutils.ProviderGenerator, path string, serviceName string, isCompact bool, output string, sort bool, version string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}

	providerConfig := map[string]interface{}{
		"source": terraformutils.ProviderSource(provider.GetName()),
	}
	if version != "" {
		providerConfig["version"] = version
	}

	if providerWithSource, ok := provider.(terraformutils.ProviderWithSource); ok {
		providerConfig["source"] = providerWithSource.GetSource()
	}

	// create provider file
	providerData := provider.GetProviderData()
	if version != "" { // Okta repeats it in its provider block.
		if blocks, ok := providerData["provider"].(map[string]interface{}); ok {
			if block, ok := blocks[provider.GetName()].(map[string]interface{}); ok && block["version"] != nil {
				block["version"] = version
			}
		}
	}
	providerData["terraform"] = map[string]interface{}{
		"required_providers": []map[string]interface{}{{
			provider.GetName(): providerConfig,
		}},
	}

	providerDataFile, err := terraformutils.Print(providerData, map[string]struct{}{}, output, sort)
	if err != nil {
		return err
	}
	if err := create.write(path+"/provider."+GetFileExtension(output), providerDataFile); err != nil {
		return err
	}

	// Merged imports prepare outputs before flattening the service groups.
	if serviceName != "" {
		SetResourceOutputs(resources, serviceName, provider.GetResourceConnections())
	}
	var connections map[string]map[string][]string
	outputs := make([]outputRef, 0, len(resources))
	for i := range resources {
		r := &resources[i]
		if !validIdentifier(r.InstanceInfo.Type) || !validIdentifier(r.ResourceName) {
			return fmt.Errorf("invalid Terraform resource address %q.%q", r.InstanceInfo.Type, r.ResourceName)
		}
		if r.Outputs == nil {
			// Standalone callers may only have resource types, not the original groups.
			if connections == nil {
				connections = provider.GetResourceConnections()
			}
			SetResourceOutputs(resources[i:i+1], r.ServiceName(), connections)
		}
		start := len(outputs)
		for j := range r.Outputs {
			outputs = append(outputs, outputRef{r.Outputs[j].Name, r})
		}
		if len(r.Outputs) > 1 {
			sorting.Func(outputs[start:], compareOutputs)
		}
	}
	if len(outputs) > 0 {
		if err := printOutputs(create, outputs, path, output, sort); err != nil {
			return err
		}
	}

	if isCompact {
		return printFile(create, resources, "resources", path, output, sort)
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
		return printFile(create, rows, fileName, path, output, sort)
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

// The HCL scanner allocates tokens even for the ASCII names in most inventories.
func validIdentifier(name string) bool {
	return plainLabel(name) || hclsyntax.ValidIdentifier(name)
}

type outputRef struct {
	name     string
	resource *terraformutils.Resource
}

func (o outputRef) value() string {
	typ, name := o.resource.InstanceInfo.Type, o.resource.ResourceName
	key := o.name
	if rest, ok := strings.CutPrefix(key, typ+"_"); ok {
		if rest, ok = strings.CutPrefix(rest, name+"_"); ok {
			key = rest
		}
	}
	return "${" + typ + "." + name + "." + key + "}"
}

func compareOutputs(a, b outputRef) int { return strings.Compare(a.name, b.name) }

func printOutputs(create fileCreator, outputs []outputRef, path, output string, sort bool) error {
	ordered := outputs
	if !sort {
		ordered = slices.Clone(outputs) // Only to find conflicts.
	}
	sorting.Func(ordered, compareOutputs)
	for i := 1; i < len(ordered); i++ {
		if ordered[i].name == ordered[i-1].name {
			r := ordered[i].resource
			return fmt.Errorf("conflicting output key for %s.%s", r.InstanceInfo.Type, r.ResourceName)
		}
	}
	path += "/outputs." + GetFileExtension(output)
	if output == "hcl" {
		return create(path, func(dst io.Writer) error {
			return terraformutils.WriteHCLBlocks(dst, func(yield func(terraformutils.HCLBlock) bool) {
				body := make(map[string]any, 1) // Each block is written before the next.
				for _, o := range outputs {
					body["value"] = o.value()
					if !yield(terraformutils.HCLBlock{Kind: "output", Name: o.name, Body: body}) {
						return
					}
				}
			}, sort)
		})
	}
	blocks := make(map[string]any, len(outputs))
	for _, o := range outputs {
		blocks[o.name] = map[string]string{"value": o.value()}
	}
	data, err := terraformutils.Print(map[string]any{"output": blocks}, nil, output, sort)
	if err != nil {
		return err
	}
	return create.write(path, data)
}

func printFile(create fileCreator, v []terraformutils.Resource, fileName, path, output string, sort bool) error {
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
			if err := create.write(filepath.Join(path, "data", fileName), content); err != nil {
				return err
			}
		}
	}

	path = filepath.Join(path, fileName+"."+GetFileExtension(output))
	if output == "hcl" {
		return create(path, func(dst io.Writer) error {
			return terraformutils.WriteHCLResources(dst, v, sort)
		})
	}
	tfFile, err := terraformutils.HclPrintResource(v, map[string]interface{}{}, output, sort)
	if err != nil {
		return err
	}
	return create.write(path, tfFile)
}

func validDataName(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, `/\:`)
}

// SetResourceOutputs resolves the same target attributes as ConnectServices.
// Only attributes present in refreshed state can be referenced by the configuration.
func SetResourceOutputs(resources []terraformutils.Resource, service string, connections map[string]map[string][]string) {
	var keys []string
	for _, targets := range connections {
		pairs := targets[service]
		if len(pairs)%2 != 0 {
			continue
		}
		for i := 1; i < len(pairs); i += 2 {
			// The default ID output below already resolves both through GetIDKey.
			if pairs[i] != "id" && pairs[i] != "self_link" {
				keys = append(keys, pairs[i])
			}
		}
	}
	slices.Sort(keys)
	keys = append(slices.Compact(keys), "") // The last one depends on the resource.
	// One array for all resources avoids an allocation for each. Its unused
	// end, if some resources lack an attribute, costs less than counting.
	all := make(terraformutils.Outputs, 0, len(resources)*len(keys))
	for i := range resources {
		r := &resources[i]
		start := len(all)
		if r.InstanceInfo.Type != "kubernetes_manifest" {
			keys[len(keys)-1] = r.GetIDKey()
			for _, key := range keys {
				if value, ok := r.InstanceState.Attributes[key]; ok {
					name := r.InstanceInfo.Type + "_" + r.ResourceName + "_" + key
					all = append(all, terraformutils.Output{Name: name, OutputState: tfcompat.OutputState{Type: "string", Value: value}})
				}
			}
		}
		r.Outputs = all[start:len(all):len(all)]
	}
}

// PrintFile creates and syncs a file without overwriting an existing one.
func PrintFile(path string, data []byte) error {
	return fileCreator(syncedFile).write(path, data)
}

func syncedFile(path string, render func(io.Writer) error) error {
	return createFile(path, render, true)
}

func stageFile(path string, render func(io.Writer) error) error {
	// Windows FlushFileBuffers requires the original writable handle.
	return createFile(path, render, runtime.GOOS == "windows")
}

// A render can fail, or panic, after part of the file was written. Never leave
// that part behind: complete blocks alone look like a valid configuration.
func createFile(path string, render func(io.Writer) error, syncNow bool) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	created, statErr := f.Stat()
	rendered := false
	defer func() {
		err = errors.Join(err, f.Close())
		if rendered && err == nil {
			return
		}
		// Another writer may own the path by now.
		if current, lstatErr := os.Lstat(path); statErr == nil && lstatErr == nil && os.SameFile(created, current) {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	err = render(f)
	if err == nil && syncNow {
		err = f.Sync()
	}
	rendered = true
	return err
}

func GetFileExtension(outputFormat string) string {
	if outputFormat == "json" {
		return "tf.json"
	}
	return "tf"
}
