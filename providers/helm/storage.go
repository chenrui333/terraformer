// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/chenrui333/terraformer/providers/kubernetes/ownership"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	_ "github.com/lib/pq" // Register the PostgreSQL driver for Helm's SQL storage.
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/release/common"
	helmrelease "helm.sh/helm/v4/pkg/release/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
)

func (d *helmReleaseDiscovery) GetRelease(namespace, name string) (*helmrelease.Release, error) {
	if len(validation.IsDNS1123Label(namespace)) != 0 || !validReleaseName(name) {
		return nil, fmt.Errorf("invalid Helm release %q", namespace+"/"+name)
	}
	releases, err := d.read(namespace, name)
	if err != nil {
		return nil, err
	}
	var latest *helmrelease.Release
	for _, r := range releases {
		if latest == nil || r.Version > latest.Version {
			latest = r
		}
	}
	if latest == nil {
		return nil, fmt.Errorf("no Helm release found for %s/%s", namespace, name)
	}
	if externallyManaged(latest) {
		return nil, importreport.Guidance(fmt.Sprintf("Helm release %q is externally managed; check its controller before adoption", namespace+"/"+name))
	}
	return latest, nil
}

// validReleaseName applies the rule of Helm's chartutil.ValidateReleaseName.
// Importing that package would compile JSON schemas whenever a command starts.
func validReleaseName(name string) bool {
	return len(name) <= 53 && len(validation.IsDNS1123Subdomain(name)) == 0
}

// decodeReleaseMetadata always sets Info, even for unknown statuses. Only
// Kubernetes ownership tombstones clear it, preserving the revision number.
func externallyManaged(r *helmrelease.Release) bool {
	return r.Info == nil
}

func (d *helmReleaseDiscovery) ListReleases() ([]*helmrelease.Release, error) {
	return d.read("", "")
}

func (d *helmReleaseDiscovery) read(namespace, name string) ([]*helmrelease.Release, error) {
	driver := os.Getenv("HELM_DRIVER")
	switch driver {
	case "memory":
		// In-memory storage cannot contain releases from another process.
		return nil, nil
	case "sql":
		return readSQLReleases(namespace, name)
	case "", "secret", "secrets", "configmap", "configmaps":
	default:
		return nil, fmt.Errorf("unknown Helm driver %q", driver)
	}
	if d.client == nil {
		session, err := resolveCluster()
		if err != nil {
			return nil, err
		}
		client, err := core.NewForConfig(session.Config)
		if err != nil {
			return nil, err
		}
		d.client = client
	}
	selector := labels.Set{"owner": "helm"}
	if name != "" {
		selector["name"] = name
	}
	opts := metav1.ListOptions{LabelSelector: selector.AsSelector().String(), Limit: 100}
	var out []*helmrelease.Release
	seen := make(map[string]bool)
	for {
		next, err := d.page(driver, namespace, opts, func(item metav1.Object, kind string, data []byte) error {
			r, err := decodeReleaseMetadata(data, item.GetNamespace(), name)
			if err != nil {
				return err
			}
			// Retain the revision as a tombstone. Dropping it here could
			// make a previous deployed revision look safe to adopt.
			if ownership.ForeignRelease(item, kind) {
				r.Info = nil
			}
			out = append(out, r)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if next == "" {
			return out, nil
		}
		if seen[next] {
			return nil, errors.New("repeated Helm storage continuation token")
		}
		seen[next] = true
		opts.Continue = next
	}
}

func (d *helmReleaseDiscovery) page(driver, namespace string, opts metav1.ListOptions, visit func(metav1.Object, string, []byte) error) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if driver == "configmap" || driver == "configmaps" {
		page, err := d.client.ConfigMaps(namespace).List(ctx, opts)
		if err != nil {
			return "", err
		}
		for i := range page.Items {
			v := &page.Items[i]
			if err := visit(v, "ConfigMap", []byte(v.Data["release"])); err != nil {
				return "", fmt.Errorf("reading ConfigMap %s/%s: %w", v.Namespace, v.Name, err)
			}
		}
		return page.Continue, nil
	}
	page, err := d.client.Secrets(namespace).List(ctx, opts)
	if err != nil {
		return "", err
	}
	for i := range page.Items {
		v := &page.Items[i]
		if err := visit(v, "Secret", v.Data["release"]); err != nil {
			return "", fmt.Errorf("reading Secret %s/%s: %w", v.Namespace, v.Name, err)
		}
	}
	return page.Continue, nil
}

// Helm's SQL driver initializes/migrates its schema on construction. Inventory
// needs just the existing release bodies, not schema writes or custom labels.
func readSQLReleases(namespace, name string) ([]*helmrelease.Release, error) {
	dsn := os.Getenv("HELM_DRIVER_SQL_CONNECTION_STRING")
	if dsn == "" {
		return nil, errors.New("HELM_DRIVER_SQL_CONNECTION_STRING is required for SQL release discovery")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rows, err := db.QueryContext(ctx, `SELECT namespace, name, body FROM releases_v1 WHERE owner = 'helm' AND ($1::text = '' OR namespace = $1) AND ($2::text = '' OR name = $2)`, namespace, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*helmrelease.Release
	for rows.Next() {
		var ns, releaseName string
		var body []byte
		if err := rows.Scan(&ns, &releaseName, &body); err != nil {
			return nil, err
		}
		r, err := decodeReleaseMetadata(body, ns, releaseName)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Helm v3/v4 store base64(gzip(JSON)); older records may omit compression.
// Never unmarshal chart files, values, hooks or rendered manifests into inventory.
func decodeReleaseMetadata(data []byte, namespace, name string) (*helmrelease.Release, error) {
	invalid := errors.New("invalid Helm release metadata")
	const maxSize = 64 << 20
	if len(data) > base64.StdEncoding.EncodedLen(maxSize) {
		return nil, invalid
	}
	raw := make([]byte, base64.StdEncoding.DecodedLen(len(data)))
	n, err := base64.StdEncoding.Decode(raw, data)
	if err != nil || n > maxSize {
		return nil, invalid
	}
	raw = raw[:n]
	if bytes.HasPrefix(raw, []byte{0x1f, 0x8b, 8}) {
		z, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, invalid
		}
		defer z.Close()
		raw, err = io.ReadAll(io.LimitReader(z, maxSize+1))
		if err != nil || len(raw) > maxSize {
			return nil, invalid
		}
	}
	var meta struct {
		Name, Namespace string
		Version         int
		Info            struct {
			Status      common.Status
			Description string
		}
		Chart struct {
			Metadata struct{ Name, Version string }
		}
	}
	if json.Unmarshal(raw, &meta) != nil || meta.Name == "" || namespace == "" || meta.Namespace != namespace || (name != "" && meta.Name != name) || meta.Version < 1 {
		return nil, invalid
	}
	return &helmrelease.Release{
		Name: meta.Name, Namespace: namespace, Version: meta.Version,
		Info:  &helmrelease.Info{Status: meta.Info.Status, Description: meta.Info.Description},
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: meta.Chart.Metadata.Name, Version: meta.Chart.Metadata.Version}},
	}, nil
}
