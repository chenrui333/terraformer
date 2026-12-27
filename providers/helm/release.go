// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	helmreleasecommon "helm.sh/helm/v4/pkg/release/common"
	helmrelease "helm.sh/helm/v4/pkg/release/v1"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	helmReleaseResourceType = "helm_release"
	helmProviderName        = "helm"
)

type ReleaseGenerator struct {
	terraformutils.Service
	discovery releaseDiscovery
}

type releaseDiscovery interface {
	GetRelease(namespace, name string) (*helmrelease.Release, error)
	ListReleases() ([]*helmrelease.Release, error)
}

type helmReleaseDiscovery struct {
	client core.CoreV1Interface
}

type releaseImportID struct {
	Namespace string
	Name      string
}

func (id releaseImportID) String() string {
	return fmt.Sprintf("%s/%s", id.Namespace, id.Name)
}

func parseReleaseImportID(value string) (releaseImportID, error) {
	parts := strings.Split(value, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return releaseImportID{}, fmt.Errorf("helm release import ID %q must be namespace/name", value)
	}
	return releaseImportID{Namespace: parts[0], Name: parts[1]}, nil
}

func (g *ReleaseGenerator) releaseDiscovery() releaseDiscovery {
	if g.discovery != nil {
		return g.discovery
	}
	g.discovery = &helmReleaseDiscovery{}
	return g.discovery
}

func (g *ReleaseGenerator) releaseIDFilters() ([]releaseImportID, error) {
	var ids []releaseImportID
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable("release") {
			continue
		}
		for _, value := range filter.AcceptableValues {
			id, err := parseReleaseImportID(value)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (g *ReleaseGenerator) InitResources() error {
	discovery := g.releaseDiscovery()
	releaseIDs, err := g.releaseIDFilters()
	if err != nil {
		return err
	}

	var releases []*helmrelease.Release
	if len(releaseIDs) > 0 {
		for _, id := range releaseIDs {
			release, err := discovery.GetRelease(id.Namespace, id.Name)
			if err != nil {
				return err
			}
			releases = append(releases, release)
		}
	} else {
		releases, err = discovery.ListReleases()
		if err != nil {
			return err
		}
	}

	g.Resources = createReleaseResources(g.selectLatestImportableReleases(releases))
	return nil
}

func (g *ReleaseGenerator) PostRefreshCleanup() {
	if len(g.Filter) == 0 {
		return
	}

	var resources []terraformutils.Resource
	for _, resource := range g.Resources {
		if !g.resourceMatchesPostRefreshFilters(resource) {
			continue
		}
		if !terraformutils.ContainsResource(resources, resource) {
			resources = append(resources, resource)
		}
	}
	g.Resources = resources
}

func (g *ReleaseGenerator) resourceMatchesPostRefreshFilters(resource terraformutils.Resource) bool {
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable("release") && len(filter.AcceptableValues) > 0 {
			if !releaseResourceMatchesIDFilter(resource, filter.AcceptableValues) {
				return false
			}
			continue
		}
		if !filter.Filter(resource) {
			return false
		}
	}
	return true
}

func releaseResourceMatchesIDFilter(resource terraformutils.Resource, acceptableValues []string) bool {
	ids := []string{}
	if resource.InstanceState != nil && resource.InstanceState.ID != "" {
		ids = append(ids, resource.InstanceState.ID)
	}
	if importID := releaseResourceImportID(resource); importID != "" {
		ids = append(ids, importID)
	}
	for _, id := range ids {
		for _, acceptableValue := range acceptableValues {
			if id == acceptableValue {
				return true
			}
		}
	}
	return false
}

func releaseResourceImportID(resource terraformutils.Resource) string {
	name := releaseResourceStringAttribute(resource, "name")
	namespace := releaseResourceStringAttribute(resource, "namespace")
	if name == "" || namespace == "" {
		return ""
	}
	return releaseImportID{Namespace: namespace, Name: name}.String()
}

func releaseResourceStringAttribute(resource terraformutils.Resource, key string) string {
	if resource.InstanceState != nil {
		if value := resource.InstanceState.Attributes[key]; value != "" {
			return value
		}
	}
	if value, ok := resource.Item[key].(string); ok {
		return value
	}
	return ""
}

// PostConvertHook drops a description that can quote a secret. The rules for
// credentials have already removed values, manifests and notes.
func (g *ReleaseGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		if description := r.InstanceState.Attributes["description"]; description == "" || isSafeReleaseDescription(description) {
			continue
		}
		if err := r.RemoveAttribute("description"); err != nil {
			return err
		}
	}
	return nil
}

func createReleaseResources(releases []*helmrelease.Release) []terraformutils.Resource {
	resources := make([]terraformutils.Resource, 0, len(releases))
	for _, release := range releases {
		if release == nil || release.Name == "" || release.Namespace == "" {
			continue
		}
		id := releaseImportID{Namespace: release.Namespace, Name: release.Name}.String()
		attributes := map[string]string{
			"name":      release.Name,
			"namespace": release.Namespace,
		}
		if chart := releaseChartName(release); chart != "" {
			attributes["chart"] = chart
		}
		if version := releaseChartVersion(release); version != "" {
			attributes["version"] = version
		}
		if description := releaseDescription(release); isSafeReleaseDescription(description) {
			attributes["description"] = description
		}

		resource := terraformutils.NewResource(
			id,
			releaseResourceName(id, release.Namespace, release.Name),
			helmReleaseResourceType,
			helmProviderName,
			attributes,
			nil,
			nil,
		)
		// Read preserves install options from prior state; only the provider's
		// namespace/name importer initializes their version-specific defaults.
		resource.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}
		resources = append(resources, resource)
	}
	return resources
}

func releaseResourceName(id, namespace, name string) string {
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("release_%s_%s_%s", namespace, name, hex.EncodeToString(sum[:8]))
}

func (g *ReleaseGenerator) selectLatestImportableReleases(releases []*helmrelease.Release) []*helmrelease.Release {
	latestByID := map[string]*helmrelease.Release{}
	for _, release := range releases {
		if release == nil || release.Name == "" || release.Namespace == "" {
			continue
		}
		id := releaseImportID{Namespace: release.Namespace, Name: release.Name}.String()
		if current, ok := latestByID[id]; ok && current.Version > release.Version {
			continue
		}
		latestByID[id] = release
	}

	ids := make([]string, 0, len(latestByID))
	for id := range latestByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	selected := make([]*helmrelease.Release, 0, len(ids))
	skipped := 0
	for _, id := range ids {
		release := latestByID[id]
		if externallyManaged(release) {
			skipped++
			g.CountSkipped(importreport.ReasonOwnership, "helm_release", id)
			continue
		}
		if !isImportableReleaseStatus(releaseStatus(release)) {
			reason := importreport.ReasonNotReady
			switch releaseStatus(release) {
			case helmreleasecommon.StatusUninstalled, helmreleasecommon.StatusUninstalling:
				reason = importreport.ReasonDeleted // helm uninstall --keep-history
			}
			g.CountSkipped(reason, "helm_release", id)
			continue
		}
		selected = append(selected, release)
	}
	if skipped != 0 {
		log.Printf("helm: skipped %d externally managed releases", skipped)
	}
	return selected
}

func isImportableReleaseStatus(status helmreleasecommon.Status) bool {
	return status == helmreleasecommon.StatusDeployed
}

func releaseStatus(release *helmrelease.Release) helmreleasecommon.Status {
	if release == nil || release.Info == nil {
		return helmreleasecommon.StatusUnknown
	}
	return release.Info.Status
}

func releaseChartName(release *helmrelease.Release) string {
	if release == nil || release.Chart == nil || release.Chart.Metadata == nil {
		return ""
	}
	return release.Chart.Metadata.Name
}

func releaseChartVersion(release *helmrelease.Release) string {
	if release == nil || release.Chart == nil || release.Chart.Metadata == nil {
		return ""
	}
	return release.Chart.Metadata.Version
}

func releaseDescription(release *helmrelease.Release) string {
	if release == nil || release.Info == nil {
		return ""
	}
	return release.Info.Description
}

func isSafeReleaseDescription(description string) bool {
	description = strings.TrimSpace(description)
	if description == "" || strings.ContainsAny(description, "\r\n") {
		return false
	}
	unsafeMarkers := []string{
		"password",
		"passwd",
		"secret",
		"token",
		"credential",
		"private key",
		"kubeconfig",
		"bearer",
		"authorization",
	}
	lowerDescription := strings.ToLower(description)
	for _, marker := range unsafeMarkers {
		if strings.Contains(lowerDescription, marker) {
			return false
		}
	}
	return true
}
