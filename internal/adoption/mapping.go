// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	strict "sigs.k8s.io/json"
)

type invalidMapping string

func (e invalidMapping) Error() string { return string(e) }
func (invalidMapping) InvalidMapping() {}

type scope struct {
	Account string `json:"account"`
	Region  string `json:"region"`
}

type workspace struct {
	label       string
	lineage     string
	providers   map[string]scope
	bound       bool
	mixed       bool
	storageOnly bool
}

var workspaceName = lazyregexp.New(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

// Require the state lineage as well as its position. Ordering alone cannot
// bind an alias safely when a reviewed file is reused with fresh snapshots.
func readMapping(path string, workspaces []workspace, snapshot *inventory.Snapshot) error {
	current := snapshotScope(snapshot)
	// A regional provider can cover a global-storage-only review. Never
	// let that exception satisfy the binding requirement for IAM or DNS.
	regionalManagement := current.Region == "global"
	for _, col := range snapshot.Collections {
		if service, _ := globalStorageARNParts(col.Type); service == "" {
			regionalManagement = false
			break
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return errors.New("cannot read --mapping")
	}
	var mapping struct {
		Version    int `json:"version"`
		Workspaces []struct {
			State     int    `json:"state"`
			Workspace string `json:"workspace"`
			Lineage   string `json:"lineage"`
			Providers []struct {
				Provider string `json:"provider"`
				scope
			} `json:"providers"`
		} `json:"workspaces"`
	}
	problems, err := strict.UnmarshalStrict(data, &mapping)
	if err != nil || len(problems) != 0 || mapping.Version != 1 || len(mapping.Workspaces) != len(workspaces) {
		return invalidMapping("expected version 1 --mapping with one workspace per state")
	}
	labels := make(map[string]bool)
	inScope := false
	for _, m := range mapping.Workspaces {
		if m.State < 1 || m.State > len(workspaces) || workspaces[m.State-1].label != "" || !workspaceName.MatchString(m.Workspace) || labels[m.Workspace] || m.Lineage == "" || len(m.Providers) == 0 {
			return invalidMapping("expected unique state numbers and workspace labels, lineage and provider bindings")
		}
		labels[m.Workspace] = true
		w := &workspaces[m.State-1]
		w.storageOnly = regionalManagement
		w.label, w.lineage = m.Workspace, m.Lineage
		w.providers = make(map[string]scope, len(m.Providers))
		keys := make(providerKeys)
		for _, p := range m.Providers {
			if keys.record(p.Provider) == "" || !accountPattern.MatchString(p.Account) || p.Region != "global" && inventory.AWSPartition(p.Region) == "" || w.providers[p.Provider].Account != "" {
				return invalidMapping(fmt.Sprintf("state %d: invalid or duplicate provider binding", m.State))
			}
			w.providers[p.Provider] = p.scope
			if p.scope == current || regionalManagement && p.Account == current.Account &&
				(snapshot.Provenance == nil || inventory.AWSPartition(p.Region) == snapshot.Provenance.Partition) {
				inScope = true
			} else {
				w.mixed = true
			}
		}
	}
	if !inScope {
		return invalidMapping("no mapped provider matches inventory scope")
	}
	return nil
}

// Within one workspace a provider configuration is either unkeyed or has
// instances of one key type. Distinct keys may bind distinct scopes.
type providerKeys map[string]byte

func (keys providerKeys) record(addr string) string {
	parts := provider.FindStringSubmatch(addr)
	if parts == nil || parts[2] == "" && parts[1] != addr {
		return ""
	}
	config := parts[1]
	var mode byte
	if addr != config {
		mode = 'n'
		if strings.HasPrefix(addr[len(config):], `["`) {
			mode = 's'
		}
	}
	if prior, ok := keys[config]; ok && prior != mode {
		return ""
	}
	keys[config] = mode
	return config
}

func (w *workspace) scopeFor(addr string, current scope) (scope, error) {
	if w.providers == nil {
		return current, nil
	}
	s, ok := w.providers[addr]
	if !ok {
		return scope{}, ambiguousOwnership("unbound provider configuration or instance in --mapping")
	}
	return s, nil
}

func snapshotScope(s *inventory.Snapshot) scope {
	return scope{s.Account, s.Region}
}
