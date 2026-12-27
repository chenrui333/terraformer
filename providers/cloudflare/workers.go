// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type WorkersGenerator struct {
	CloudflareService
}

type cloudflareWorker struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var cloudflareWorkerComputedKeys = []string{
	"^created_on$",
	"^deployed_on$",
	"^id$",
	"^references$",
	"^references\\..*$",
	"^updated_on$",
}

func (g *WorkersGenerator) InitResources() error {
	ctx := context.Background()
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}
	accountID := g.accountID()
	if err := g.appendWorkerRouteResources(ctx, api, accountID); err != nil {
		return err
	}
	if accountID == "" {
		return nil
	}
	account := cf.AccountIdentifier(accountID)
	if err := g.appendWorkerResources(ctx, api, accountID); err != nil {
		return err
	}
	if err := g.appendWorkerCustomDomainResources(ctx, api, accountID); err != nil {
		return err
	}
	if err := g.appendWorkerCronTriggerResources(ctx, api, account); err != nil {
		return err
	}
	if err := g.appendWorkersForPlatformsDispatchNamespaceResources(ctx, api, accountID); err != nil {
		return err
	}
	return nil
}

// A token can read zones in several accounts. Keep routes in the same account
// as the Workers they invoke; without an account ID, import every route.
func (g *WorkersGenerator) appendWorkerRouteResources(ctx context.Context, api *cf.API, accountID string) error {
	zones, err := scopedZones(ctx, api, accountID)
	if err != nil {
		return err
	}
	for _, zone := range zones {
		routes, err := listWorkerRoutes(ctx, api, zone.ID)
		if err != nil {
			return err
		}
		for _, route := range routes {
			if route.ID == "" {
				continue
			}
			g.Resources = append(g.Resources, workerRouteResource(zone, route))
		}
	}
	return nil
}

func workerRouteResource(zone cf.Zone, route cf.WorkerRoute) terraformutils.Resource {
	resource := terraformutils.NewResource(
		route.ID,
		cloudflareResourceName(zone.Name, route.Pattern, route.ID),
		"cloudflare_workers_route",
		"cloudflare",
		map[string]string{"zone_id": zone.ID},
		[]string{},
		map[string]interface{}{},
	)
	setCloudflareImportID(&resource, zone.ID+"/"+route.ID)
	return resource
}

func listWorkerRoutes(ctx context.Context, api *cf.API, zoneID string) ([]cf.WorkerRoute, error) {
	var routes []cf.WorkerRoute
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/zones/%s/workers/routes?%s", zoneID, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageRoutes []cf.WorkerRoute
		if err := json.Unmarshal(response.Result, &pageRoutes); err != nil {
			return nil, err
		}
		routes = append(routes, pageRoutes...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return routes, nil
}

func listWorkers(ctx context.Context, api *cf.API, accountID string) ([]cloudflareWorker, error) {
	var workers []cloudflareWorker
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/accounts/%s/workers/workers?%s", accountID, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageWorkers []cloudflareWorker
		if err := json.Unmarshal(response.Result, &pageWorkers); err != nil {
			return nil, err
		}
		workers = append(workers, pageWorkers...)
		if !cloudflareAdvanceWorkersPagination(response.ResultInfo, &page, &cursor, len(pageWorkers)) {
			break
		}
	}
	return workers, nil
}

func cloudflareAdvanceWorkersPagination(info *cf.ResultInfo, page *int, cursor *string, itemCount int) bool {
	if cloudflareAdvancePagination(info, page, cursor) {
		return true
	}
	if *cursor != "" {
		return false
	}
	pageSize := cloudflarePageSize
	if info != nil && info.PerPage > 0 {
		pageSize = info.PerPage
	}
	if itemCount < pageSize {
		return false
	}
	*page++
	return true
}

func listWorkerCustomDomains(ctx context.Context, api *cf.API, accountID string) ([]cf.WorkersDomain, error) {
	var domains []cf.WorkersDomain
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/accounts/%s/workers/domains?%s", accountID, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageDomains []cf.WorkersDomain
		if err := json.Unmarshal(response.Result, &pageDomains); err != nil {
			return nil, err
		}
		domains = append(domains, pageDomains...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return domains, nil
}

func listWorkerScripts(ctx context.Context, api *cf.API, accountID string) ([]cf.WorkerMetaData, error) {
	var scripts []cf.WorkerMetaData
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/accounts/%s/workers/scripts?%s", accountID, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageScripts []cf.WorkerMetaData
		if err := json.Unmarshal(response.Result, &pageScripts); err != nil {
			return nil, err
		}
		scripts = append(scripts, pageScripts...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return scripts, nil
}

func listWorkersForPlatformsDispatchNamespaces(
	ctx context.Context,
	api *cf.API,
	accountID string,
) ([]cf.WorkersForPlatformsDispatchNamespace, error) {
	var namespaces []cf.WorkersForPlatformsDispatchNamespace
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/accounts/%s/workers/dispatch/namespaces?%s", accountID, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageNamespaces []cf.WorkersForPlatformsDispatchNamespace
		if err := json.Unmarshal(response.Result, &pageNamespaces); err != nil {
			return nil, err
		}
		namespaces = append(namespaces, pageNamespaces...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return namespaces, nil
}

func workerCustomDomainAttributes(accountID string, domain cf.WorkersDomain) map[string]string {
	attributes := map[string]string{
		"account_id": accountID,
		"hostname":   domain.Hostname,
		"service":    domain.Service,
	}
	if domain.Environment != "" {
		attributes["environment"] = domain.Environment
	}
	if domain.ZoneID != "" {
		attributes["zone_id"] = domain.ZoneID
	}
	if domain.ZoneName != "" {
		attributes["zone_name"] = domain.ZoneName
	}
	return attributes
}

func workerCronTriggerAttributes(
	accountID string,
	scriptName string,
	schedules []cf.WorkerCronTrigger,
) map[string]string {
	attributes := map[string]string{
		"account_id":  accountID,
		"script_name": scriptName,
		"schedules.#": strconv.Itoa(len(schedules)),
	}
	for index, schedule := range schedules {
		attributes[fmt.Sprintf("schedules.%d.cron", index)] = schedule.Cron
	}
	return attributes
}

func cloudflareWorkerResource(accountID string, worker cloudflareWorker) (terraformutils.Resource, bool) {
	if accountID == "" || worker.ID == "" || worker.Name == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		worker.ID,
		cloudflareResourceName(accountID, worker.Name, worker.ID),
		"cloudflare_worker",
		"cloudflare",
		map[string]string{
			"account_id": accountID,
			"name":       worker.Name,
		},
		[]string{},
		map[string]interface{}{},
	)
	setCloudflareImportID(&resource, accountID+"/"+worker.ID)
	// Read retains the flatmap seed's synthetic previews_base_config.placement
	// object. Import initializes absent placement as null and sets trace defaults.
	resource.InstanceState.Meta[tfcompat.MetaKeyImportBeforeRead] = true
	resource.IgnoreKeys = append(resource.IgnoreKeys, cloudflareWorkerComputedKeys...)
	return resource, true
}

func (g *WorkersGenerator) appendWorkerResources(ctx context.Context, api *cf.API, accountID string) error {
	workers, err := listWorkers(ctx, api, accountID)
	if err != nil {
		if cloudflareNotFoundError(err) {
			return nil
		}
		return fmt.Errorf("list Workers for account %q: %w", accountID, err)
	}
	for _, worker := range workers {
		resource, ok := cloudflareWorkerResource(accountID, worker)
		if !ok {
			continue
		}
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *WorkersGenerator) appendWorkerCustomDomainResources(ctx context.Context, api *cf.API, accountID string) error {
	domains, err := listWorkerCustomDomains(ctx, api, accountID)
	if err != nil {
		return err
	}
	for _, domain := range domains {
		if domain.ID == "" {
			continue
		}
		resource := terraformutils.NewResource(
			domain.ID,
			cloudflareResourceName(accountID, domain.Hostname, domain.ID),
			"cloudflare_workers_custom_domain",
			"cloudflare",
			workerCustomDomainAttributes(accountID, domain),
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, accountID+"/"+domain.ID)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *WorkersGenerator) appendWorkerCronTriggerResources(
	ctx context.Context,
	api *cf.API,
	account *cf.ResourceContainer,
) error {
	scripts, err := listWorkerScripts(ctx, api, account.Identifier)
	if err != nil {
		return err
	}
	for _, script := range scripts {
		if script.ID == "" {
			continue
		}
		schedules, err := api.ListWorkerCronTriggers(ctx, account, cf.ListWorkerCronTriggersParams{ScriptName: script.ID})
		if err != nil {
			if cloudflareNotFoundError(err) {
				continue
			}
			return err
		}
		if len(schedules) == 0 {
			continue
		}
		resource := terraformutils.NewResource(
			script.ID,
			cloudflareResourceName(account.Identifier, script.ID, "cron_trigger"),
			"cloudflare_workers_cron_trigger",
			"cloudflare",
			workerCronTriggerAttributes(account.Identifier, script.ID, schedules),
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, account.Identifier+"/"+script.ID)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *WorkersGenerator) appendWorkersForPlatformsDispatchNamespaceResources(
	ctx context.Context,
	api *cf.API,
	accountID string,
) error {
	namespaces, err := listWorkersForPlatformsDispatchNamespaces(ctx, api, accountID)
	if err != nil {
		return err
	}
	for _, namespace := range namespaces {
		if namespace.NamespaceName == "" {
			continue
		}
		resource := terraformutils.NewResource(
			namespace.NamespaceName,
			cloudflareResourceName(accountID, namespace.NamespaceName),
			"cloudflare_workers_for_platforms_dispatch_namespace",
			"cloudflare",
			map[string]string{
				"account_id":     accountID,
				"name":           namespace.NamespaceName,
				"namespace_name": namespace.NamespaceName,
			},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, accountID+"/"+namespace.NamespaceName)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}
