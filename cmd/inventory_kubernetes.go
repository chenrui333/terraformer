//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/providers/kubernetes/ownership"
	"k8s.io/apimachinery/pkg/api/validate/content"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// A local list has no independently verified cluster or collection scope.
// Keep it distinct from account snapshots used by compare and adoption.
type clusterObservation struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	Ownership  string `json:"ownership"`
	ownership.Evidence
}

var apiVersionPattern = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*/)?[a-z][a-z0-9]*$`)
var kindPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

func validObjectName(name string) bool {
	return name != "" && len(content.IsPathSegmentName(name)) == 0
}

func writeKubernetesInventory(out io.Writer, path string) error {
	var report clusterReport
	if err := report.read(path); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

type clusterReport struct {
	Version   int                  `json:"version"`
	Provider  string               `json:"provider"`
	Scope     string               `json:"scope"`
	Resources []clusterObservation `json:"resources"`
}

func (report *clusterReport) read(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// Bound the input, including whitespace. Never include decoder errors or
	// object bodies in diagnostics: snapshots can contain arbitrary secrets.
	const maxBytes = 64 << 20
	input := &io.LimitedReader{R: f, N: maxBytes + 1}
	decoder := json.NewDecoder(input)
	var list struct {
		metav1.TypeMeta
		Metadata metav1.ListMeta   `json:"metadata"`
		Items    []json.RawMessage `json:"items"`
	}
	if decoder.Decode(&list) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || input.N == 0 ||
		!apiVersionPattern.MatchString(list.APIVersion) || !kindPattern.MatchString(list.Kind) || !strings.HasSuffix(list.Kind, "List") || list.Items == nil {
		return errors.New("expected a single kubectl JSON list of at most 64 MiB")
	}
	if (list.Kind == "List" && list.APIVersion != "v1") || list.Kind == "PartialObjectMetadataList" {
		return errors.New("unsupported Kubernetes list type")
	}
	if list.Metadata.Continue != "" || (list.Metadata.RemainingItemCount != nil && *list.Metadata.RemainingItemCount != 0) {
		return errors.New("incomplete Kubernetes list: collect all pages before reporting")
	}
	*report = clusterReport{1, "kubernetes", "snapshot", make([]clusterObservation, len(list.Items))}
	kind := strings.TrimSuffix(list.Kind, "List")
	for i, raw := range list.Items {
		row, err := inspectListItem(raw, list.APIVersion, kind)
		if err != nil {
			return err
		}
		report.Resources[i] = row
	}
	// Different served API versions of the same group/kind are not distinct
	// objects. Do not silently pick one version's ownership evidence.
	slices.SortFunc(report.Resources, compareObservation)
	for i := 1; i < len(report.Resources); i++ {
		if compareObservation(report.Resources[i-1], report.Resources[i]) == 0 {
			return errors.New("duplicate Kubernetes identity in snapshot")
		}
	}
	return nil
}

func compareObservation(a, b clusterObservation) int {
	group := func(api string) string {
		if name, _, ok := strings.Cut(api, "/"); ok {
			return name
		}
		return ""
	}
	return cmp.Or(cmp.Compare(group(a.APIVersion), group(b.APIVersion)), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
}

func inspectListItem(raw json.RawMessage, version, kind string) (clusterObservation, error) {
	var item struct {
		metav1.TypeMeta
		Metadata    metav1.ObjectMeta `json:"metadata"`
		Spec        json.RawMessage   `json:"spec"`
		Provisioner json.RawMessage   `json:"provisioner"`
		Items       json.RawMessage   `json:"items"`
	}
	invalid := errors.New("invalid Kubernetes list item or missing object identity")
	if json.Unmarshal(raw, &item) != nil {
		return clusterObservation{}, invalid
	}
	if kind != "" {
		// Typed lists can omit the per-item TypeMeta. A generic v1/List
		// may contain unrelated groups and cannot supply those defaults.
		if (item.Kind != "" && item.Kind != kind) || (item.APIVersion != "" && item.APIVersion != version) {
			return clusterObservation{}, invalid
		}
		item.Kind, item.APIVersion = kind, version
	}
	meta := &item.Metadata
	if !apiVersionPattern.MatchString(item.APIVersion) || !kindPattern.MatchString(item.Kind) || item.Items != nil ||
		!validObjectName(meta.Name) || (meta.Namespace != "" && !validObjectName(meta.Namespace)) {
		return clusterObservation{}, invalid
	}
	for _, ref := range meta.OwnerReferences {
		if !apiVersionPattern.MatchString(ref.APIVersion) || !kindPattern.MatchString(ref.Kind) || !validObjectName(ref.Name) {
			return clusterObservation{}, invalid
		}
	}
	// Validate the typed metadata before passing it to unstructured accessors,
	// which can otherwise log malformed managedFields values to stderr.
	metadata, err := runtime.DefaultUnstructuredConverter.ToUnstructured(meta)
	if err != nil {
		return clusterObservation{}, invalid
	}
	object := map[string]any{"apiVersion": item.APIVersion, "kind": item.Kind, "metadata": metadata}
	secret := item.APIVersion == "v1" && item.Kind == "Secret"
	group, _, _ := strings.Cut(item.APIVersion, "/")
	if !secret && !ownership.SensitiveGroup(group) && len(item.Spec) != 0 {
		var spec map[string]any
		if json.Unmarshal(item.Spec, &spec) != nil {
			return clusterObservation{}, invalid
		}
		object["spec"] = spec
	}
	if group == "storage.k8s.io" && item.Kind == "StorageClass" && len(item.Provisioner) > 0 {
		var provisioner string
		if json.Unmarshal(item.Provisioner, &provisioner) != nil {
			return clusterObservation{}, invalid
		}
		object["provisioner"] = provisioner
	}
	e := ownership.Inspect(object)
	if group == "external-secrets.io" && e.ExternalSecretReferences(item.Kind, meta.Namespace, meta.Name, item.Spec) != nil {
		return clusterObservation{}, invalid
	}
	if secret {
		e.MetadataOnly = true
	}
	classification := "unknown"
	if len(e.Owners) != 0 {
		classification = "external"
	} else if len(e.Hints) != 0 {
		classification = "hint"
	}
	return clusterObservation{item.APIVersion, item.Kind, meta.Namespace, meta.Name, classification, e}, nil
}
