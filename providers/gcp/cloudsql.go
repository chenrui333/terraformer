// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
)

const (
	sqlInstance = "sql_database_instance"
	sqlDatabase = "sql_database"
)

type CloudSQLGenerator struct {
	GCPService
}

func (g *CloudSQLGenerator) InitResources() error {
	ctx := context.Background()
	svc, err := sqladmin.NewService(ctx)
	if err != nil {
		return err
	}
	return g.loadDBInstances(ctx, svc, g.GetArgs()["project"].(string))
}

func (g *CloudSQLGenerator) loadDBInstances(ctx context.Context, svc *sqladmin.Service, project string) error {
	var instances, parents []string
	if g.selects(sqlInstance, sqlDatabase) {
		instances = g.exactNames(sqlInstance, "", "name")
	} else {
		instances = []string{}
	}
	var children map[string][]string
	if g.selects(sqlDatabase, sqlInstance) {
		parents = slices.DeleteFunc(g.values(sqlDatabase, "instance"), func(name string) bool { return !resourceSegment(name) })
		if ids := g.values(sqlDatabase, "id"); ids != nil {
			children = make(map[string][]string)
			names := g.values(sqlDatabase, "name")
			for _, id := range ids {
				parent, name, _ := strings.Cut(id, ":")
				if resourceSegment(parent) && resourceSegment(name) && matchesValue(parents, parent) && matchesValue(names, name) {
					children[parent] = append(children[parent], name)
				}
			}
			parents = make([]string, 0, len(children))
			for name := range children {
				parents = append(parents, name)
			}
			slices.Sort(parents)
		}
	} else {
		parents = []string{}
	}

	var resources []terraformutils.Resource
	visit := func(instance *sqladmin.DatabaseInstance) error {
		if instance.Project != project || !resourceSegment(instance.Name) {
			return errors.New("cloudsql: invalid instance identity")
		}
		if instance.State != "RUNNABLE" || instance.OnPremisesConfiguration != nil || instance.InstanceType == "ON_PREMISES_INSTANCE" {
			return nil
		}
		if instance.Settings == nil || instance.Settings.Tier == "" || instance.DatabaseVersion == "" {
			return errors.New("cloudsql: incomplete instance settings")
		}
		name := instance.Name
		if matchesValue(instances, name) {
			resources = append(resources, terraformutils.NewResource(name, name, "google_"+sqlInstance, g.ProviderName,
				map[string]string{"project": project, "name": name, "deletion_protection": "true"}, nil, nil))
		}
		// Replicas share the primary's databases. The provider cannot read
		// database settings on a stopped instance (activation policy NEVER).
		if !matchesValue(parents, name) || instance.MasterInstanceName != "" || instance.InstanceType != "CLOUD_SQL_INSTANCE" || instance.Settings.ActivationPolicy != "ALWAYS" {
			return nil
		}
		dbs, err := g.loadDBs(ctx, svc, instance, children[name])
		if err != nil {
			return fmt.Errorf("list cloudsql databases: %w", err)
		}
		resources = append(resources, dbs...)
		return nil
	}
	if instances == nil || parents == nil {
		err := svc.Instances.List(project).Pages(ctx, func(page *sqladmin.InstancesListResponse) error {
			if len(page.Warnings) != 0 {
				return errors.New("cloudsql: instance list returned warnings; inventory may be incomplete")
			}
			for _, instance := range page.Items {
				if err := visit(instance); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("list cloudsql instances: %w", err)
		}
	} else {
		targets := slices.Clone(instances)
		for _, name := range parents {
			if !slices.Contains(instances, name) {
				targets = append(targets, name)
			}
		}
		for _, name := range targets {
			instance, err := svc.Instances.Get(project, name).Context(ctx).Do()
			if err != nil {
				return fmt.Errorf("get cloudsql instance: %w", err)
			}
			if instance.Name != name {
				return errors.New("cloudsql: unexpected instance identity")
			}
			if err := visit(instance); err != nil {
				return err
			}
		}
	}
	g.Resources = resources
	return nil
}

func (g *CloudSQLGenerator) loadDBs(ctx context.Context, svc *sqladmin.Service, instance *sqladmin.DatabaseInstance, names []string) ([]terraformutils.Resource, error) {
	project, parent := instance.Project, instance.Name
	var databases []*sqladmin.Database
	if names == nil {
		// Unlike instances.list, databases.list has no page token.
		page, err := svc.Databases.List(project, parent).Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		databases = page.Items
	} else {
		for _, name := range names {
			db, err := svc.Databases.Get(project, parent, name).Context(ctx).Do()
			if err != nil {
				return nil, err
			}
			if db.Name != name {
				return nil, errors.New("unexpected database name")
			}
			databases = append(databases, db)
		}
	}
	var resources []terraformutils.Resource
	for _, db := range databases {
		if db.Instance != parent || db.Project != project || !resourceSegment(db.Name) {
			return nil, errors.New("invalid database identity")
		}
		if sqlSystemDatabase(instance.DatabaseVersion, db.Name) {
			continue
		}
		id := parent + ":" + db.Name
		r := terraformutils.NewResource(id, id, "google_"+sqlDatabase, g.ProviderName,
			map[string]string{"project": project, "instance": parent, "name": db.Name}, nil, nil)
		// Preserve Terraformer's instance:database filter and read identity;
		// the provider importer accepts a path, not a colon-delimited ID.
		r.InstanceState.Meta = map[string]interface{}{"import_id": "projects/" + project + "/instances/" + parent + "/databases/" + db.Name}
		resources = append(resources, r)
	}
	return resources, nil
}

func sqlSystemDatabase(version, name string) bool {
	switch {
	case strings.HasPrefix(version, "POSTGRES"):
		return name == "postgres" || name == "template0" || name == "template1" || name == "cloudsqladmin"
	case strings.HasPrefix(version, "MYSQL"):
		return slices.Contains([]string{"information_schema", "performance_schema", "mysql", "sys"}, strings.ToLower(name))
	case strings.HasPrefix(version, "SQLSERVER"):
		return slices.Contains([]string{"master", "model", "msdb", "tempdb"}, strings.ToLower(name))
	}
	return false
}

func (g *CloudSQLGenerator) PostConvertHook() error {
	instances := make(map[string]string)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_"+sqlInstance {
			instances[r.InstanceState.Attributes["name"]] = r.ResourceName
			// Google v8.12 flattens an absent read-pool policy to a disabled
			// block with zero bounds, but rejects explicit bounds below one.
			settings, _ := r.Item["settings"].([]interface{})
			for _, item := range settings {
				setting, _ := item.(map[string]interface{})
				pools, _ := setting["read_pool_auto_scale_config"].([]interface{})
				for _, entry := range pools {
					pool, _ := entry.(map[string]interface{})
					for _, field := range []string{"min_node_count", "max_node_count"} {
						if r.InstanceState.Attributes["settings.0.read_pool_auto_scale_config.0."+field] == "0" {
							delete(pool, field)
						}
					}
				}
			}
		}
	}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_"+sqlDatabase {
			if label, ok := instances[r.InstanceState.Attributes["instance"]]; ok {
				r.Item["instance"] = "${google_sql_database_instance." + label + ".name}"
			}
		}
	}
	return nil
}
