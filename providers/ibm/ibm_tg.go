// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	tg "github.com/IBM/networking-go-sdk/transitgatewayapisv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// TGGenerator ...
type TGGenerator struct {
	IBMService
}

func (g TGGenerator) createTransitGatewayResources(gatewayID, gatewayName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		gatewayID,
		normalizeResourceName(gatewayName, false),
		"ibm_tg_gateway",
		"ibm",
		[]string{})
	return resource
}

func (g TGGenerator) createTransitGatewayConnectionResources(gatewayID, connectionID, connectionName string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", gatewayID, connectionID),
		normalizeResourceName(connectionName, false),
		"ibm_tg_connection",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

// CreateVersionDate requires mandatory version attribute. Any date from 2019-12-13 up to the currentdate may be provided. Specify the current date to request the latest version.
func CreateVersionDate() *string {
	version := time.Now().Format("2006-01-02")
	return &version
}

// InitResources ...
func (g *TGGenerator) InitResources() error {
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}
	tgURL := "https://transit.cloud.ibm.com/v1"
	transitgatewayOptions := &tg.TransitGatewayApisV1Options{
		URL: envFallBack([]string{"IBMCLOUD_TG_API_ENDPOINT"}, tgURL),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    GetAuthEndPoint(),
		},
		Version: CreateVersionDate(),
	}

	tgclient, err := tg.NewTransitGatewayApisV1(transitgatewayOptions)
	if err != nil {
		return err
	}
	tgclient.EnableRetries(readRetries, longestRetryWait)
	return g.discoverTransitGateways(tgclient)
}

func (g *TGGenerator) discoverTransitGateways(tgclient *tg.TransitGatewayApisV1) error {
	gateways, err := cursorPages(func(start *string) (page[tg.TransitGateway], error) {
		list, _, err := tgclient.ListTransitGateways(&tg.ListTransitGatewaysOptions{Start: start})
		if err != nil || list == nil {
			return page[tg.TransitGateway]{}, pageError(err)
		}
		p := page[tg.TransitGateway]{items: list.TransitGateways}
		if list.Next != nil {
			p.next, err = startToken(list.Next.Start, list.Next.Href)
		}
		return p, err
	}, func(item *tg.TransitGateway) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("listing transit gateways: %w", err)
	}
	for _, gateway := range gateways {
		g.Resources = append(g.Resources, g.createTransitGatewayResources(*gateway.ID, *gateway.Name))
		dependsOn := []string{parentID("ibm_tg_gateway", *gateway.ID)}
		connections, err := cursorPages(func(start *string) (page[tg.TransitGatewayConnectionCust], error) {
			list, _, err := tgclient.ListTransitGatewayConnections(&tg.ListTransitGatewayConnectionsOptions{TransitGatewayID: gateway.ID, Start: start})
			if err != nil || list == nil {
				return page[tg.TransitGatewayConnectionCust]{}, pageError(err)
			}
			p := page[tg.TransitGatewayConnectionCust]{items: list.Connections, total: list.TotalCount}
			if list.Next != nil {
				p.next, err = startToken(list.Next.Start, list.Next.Href)
			}
			return p, err
		}, func(item *tg.TransitGatewayConnectionCust) *string { return item.ID })
		if err != nil {
			return fmt.Errorf("error listing Transit Gateway connections: %w", err)
		}
		for _, connection := range connections {
			g.Resources = append(g.Resources, g.createTransitGatewayConnectionResources(*gateway.ID, *connection.ID, *connection.Name, dependsOn))
		}
	}
	return g.finishInventory()
}
