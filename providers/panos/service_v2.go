// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

// Check the same constraints on discovery XML and on the independent provider
// read. If a selected entry changes to an unsupported variant, fail the import.
type objectFields struct {
	DisableOverride *string          `xml:"disable-override" json:"disable_override"`
	Static          []string         `xml:"static>member" json:"static"`
	Dynamic         *struct{}        `xml:"dynamic" json:"dynamic"`
	Members         []string         `xml:"members>member" json:"members"`
	Tags            []string         `xml:"tag>member" json:"tags"`
	Protocol        *serviceProtocol `xml:"protocol" json:"protocol"`
	Color           *string          `xml:"color" json:"color"`
}

type serviceProtocol struct {
	TCP     *servicePorts `xml:"tcp" json:"tcp,omitempty"`
	UDP     *servicePorts `xml:"udp" json:"udp,omitempty"`
	Unknown []struct{}    `xml:",any" json:"-"`
}

type servicePorts struct {
	Destination string          `xml:"port" json:"destination_port"`
	Source      *string         `xml:"source-port" json:"source_port,omitempty"`
	Override    *serviceTimeout `xml:"override>yes" json:"override,omitempty"`
}

type serviceTimeout struct {
	Timeout   *int64 `xml:"timeout" json:"timeout,omitempty"`
	Halfclose *int64 `xml:"halfclose-timeout" json:"halfclose_timeout,omitempty"`
	Timewait  *int64 `xml:"timewait-timeout" json:"timewait_timeout,omitempty"`
}

// panos_administrative_tag in 2.0.15 excludes color18 from its enumeration.
var tagColor = lazyregexp.New(`^color([1-9]|1[0-79]|[23][0-9]|4[0-2])$`)

func validNames(names []string) bool {
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return false
		}
	}
	return true
}

func (o *objectFields) importable(service, name string) bool {
	// The pinned address and application group schemas accept both override
	// settings; the group, service and tag schemas accept only "no".
	if v := o.DisableOverride; v != nil && *v != "no" &&
		(*v != "yes" || service != "addresses" && service != "application_groups") || !validNames(o.Tags) {
		return false
	}
	switch service {
	case "application_groups":
		// Application groups have no configurable tags.
		return len(o.Tags) == 0 && len(o.Members) > 0 && validNames(o.Members)
	case "address_groups":
		return o.Dynamic == nil && len(o.Static) > 0 && validNames(o.Static)
	case "service_groups":
		return len(o.Members) > 0 && validNames(o.Members)
	case "tags":
		return o.Color == nil || tagColor.MatchString(*o.Color)
	case "services":
		// Built-in service objects are references, not user-owned inventory.
		if name == "service-http" || name == "service-https" {
			return false
		}
		p := o.Protocol
		if p == nil || len(p.Unknown) != 0 || (p.TCP == nil) == (p.UDP == nil) {
			return false
		}
		ports := p.TCP
		if p.UDP != nil {
			ports = p.UDP
			// A missing UDP timeout would plan the provider default (30).
			if v := ports.Override; v != nil && (v.Timeout == nil || v.Halfclose != nil || v.Timewait != nil) {
				return false
			}
		}
		return strings.TrimSpace(ports.Destination) != ""
	}
	return true
}
