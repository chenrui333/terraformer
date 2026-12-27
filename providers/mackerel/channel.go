// SPDX-License-Identifier: Apache-2.0

package mackerel

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/mackerelio/mackerel-client-go"
)

// ChannelGenerator ...
type ChannelGenerator struct {
	MackerelService
}

// The provider requires the URL of these channels, which Mackerel returns in
// full. Anyone who knows such a URL can post to the channel.
const channelURLReason = "its URL can be a credential, and would be written to configuration and state"

func (g *ChannelGenerator) createResources(channels []*mackerel.Channel) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	for _, channel := range channels {
		switch {
		case channel.Type == "email" && channel.Events != nil:
			resources = append(resources, g.createResource(channel.ID))
		case channel.Type == "slack", channel.Type == "webhook", channel.Type == "google-chat":
			if err := g.SkipResource(importreport.ReasonCredential, "mackerel_channel", channel.ID, channelURLReason); err != nil {
				return nil, err
			}
		default:
			if err := g.SkipResource(importreport.ReasonUnsupported, "mackerel_channel", channel.ID, "the provider only manages email channels with events"); err != nil {
				return nil, err
			}
		}
	}
	return resources, nil
}

func (g *ChannelGenerator) createResource(channelID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		channelID,
		fmt.Sprintf("channel_%s", channelID),
		"mackerel_channel",
		"mackerel",
		[]string{},
	)
}

// InitResources Generate TerraformResources from Mackerel API,
// from each channel create 1 TerraformResource.
// Need Channel ID as ID for terraform resource
func (g *ChannelGenerator) InitResources() error {
	client := g.Args["mackerelClient"].(*mackerel.Client)
	channels, err := client.FindChannels()
	if err != nil {
		return err
	}
	resources, err := g.createResources(channels)
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, resources...)
	return nil
}
