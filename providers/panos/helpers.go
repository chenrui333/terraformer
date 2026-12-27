// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"unicode"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/dev"
	panoserrors "github.com/PaloAltoNetworks/pango/errors"
	"github.com/PaloAltoNetworks/pango/netw"
	"github.com/PaloAltoNetworks/pango/pnrm"
	"github.com/PaloAltoNetworks/pango/poli"
	"github.com/PaloAltoNetworks/pango/vsys"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"golang.org/x/text/secure/precis"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

func Initialize() (interface{}, error) {
	// The CLI connects to the device before it calls PanosProvider.Init.
	if err := checkProviderVersion(); err != nil {
		return nil, err
	}
	return connect()
}

func connect() (interface{}, error) {
	client, err := pango.Connect(pango.Client{
		CheckEnvironment: true,
	})
	if refusal, ok := errors.AsType[panoserrors.Panos](err); ok && slices.Contains([]int{16, 403}, refusal.Code) {
		return nil, importreport.WithReason(importreport.ReasonAuthentication, err)
	}
	if err != nil {
		return nil, err
	}
	// Give the namespaces that discovery reads a client that checks replies.
	switch c := client.(type) {
	case *pango.Firewall:
		api := checkedClient{c}
		c.Network = netw.FirewallNamespace(api)
		c.Device = dev.FirewallNamespace(api)
		c.Policies = poli.FirewallNamespace(api)
		c.Objects.Initialize(api)
		c.Vsys = vsys.FirewallNamespace(api)
	case *pango.Panorama:
		api := checkedClient{c}
		c.Network = netw.PanoramaNamespace(api)
		c.Device = dev.PanoramaNamespace(api)
		c.Policies = poli.PanoramaNamespace(api)
		c.Objects.Initialize(api)
		c.Vsys = vsys.PanoramaNamespace(api)
		c.Panorama = pnrm.PanoramaNamespace(api)
	}
	return client, nil
}

// SelectVsys connects to the device and returns the virtual systems to import.
// A device reports no objects for a vsys that does not exist, so a firewall
// must list each requested name unless it refuses the list. Panorama ignores the names.
func SelectVsys(names []string) ([]string, interface{}, error) {
	client, err := Initialize()
	if err != nil {
		return nil, nil, err
	}

	switch c := client.(type) {
	case *pango.Panorama:
		if len(names) == 0 {
			names = []string{"shared"}
		}
		return names, c, nil
	case *pango.Firewall:
		existing, err := c.Vsys.GetList()
		// Operation denied, unauthorized request, and forbidden.
		refusal, ok := errors.AsType[panoserrors.Panos](err)
		if ok && slices.Contains([]int{15, 16, 403}, refusal.Code) && len(names) > 0 {
			// An account limited to one vsys may not be able to list them.
			log.Printf("panos: the device refused to list virtual systems; cannot verify that %q exist", names)
			return names, c, nil
		}
		if err != nil {
			return nil, nil, importreport.Guidance("panos: cannot list virtual systems; check that the device is reachable and the account can read its configuration")
		}
		if len(names) == 0 {
			if len(existing) == 0 {
				return nil, nil, importreport.Guidance("panos: the device returned no virtual systems")
			}
			return existing, c, nil
		}
		for _, name := range names {
			if name != "shared" && !slices.Contains(existing, name) {
				return nil, nil, importreport.Guidance(fmt.Sprintf("panos: the selected vsys %q does not exist", name))
			}
		}
		return names, c, nil
	}

	return nil, nil, fmt.Errorf("client type not supported")
}

func FilterCallableResources(client interface{}, resources []string) []string {
	var prefix string
	switch client.(type) {
	case *pango.Panorama:
		prefix = "panorama_"
	case *pango.Firewall:
		prefix = "firewall_"
	default:
		return nil
	}

	// Import expands "*" across both device types, so resolve it here instead.
	var selected []string
	if slices.Contains(resources, "*") {
		for name := range (&PanosProvider{}).GetSupportedService() {
			if strings.HasPrefix(name, prefix) {
				selected = append(selected, name)
			}
		}
		slices.Sort(selected)
		return selected
	}

	for _, name := range resources {
		if strings.HasPrefix(name, prefix) {
			selected = append(selected, name)
		}
	}
	return selected
}

func normalizeResourceName(s string) string {
	normalize := precis.NewIdentifier(
		precis.AdditionalMapping(func() transform.Transformer {
			return transform.Chain(norm.NFD, transform.RemoveFunc(func(r rune) bool { //nolint
				return unicode.Is(unicode.Mn, r)
			}))
		}),
		precis.Norm(norm.NFC),
	)

	r := strings.NewReplacer(" ", "_",
		"!", "_",
		"\"", "_",
		"#", "_",
		"%", "_",
		"&", "_",
		"'", "_",
		"(", "_",
		")", "_",
		"{", "_",
		"}", "_",
		"*", "_",
		"+", "_",
		",", "_",
		"-", "_",
		".", "_",
		"/", "_",
		"|", "_",
		"\\", "_",
		":", "_",
		";", "_",
		">", "_",
		"=", "_",
		"<", "_",
		"?", "_",
		"[", "_",
		"]", "_",
		"^", "_",
		"`", "_",
		"~", "_",
		"$", "_",
		"@", "_at_")
	replaced := r.Replace(strings.ToLower(s))

	result, err := normalize.String(replaced)
	if err != nil {
		return replaced
	}

	return result
}

type getListWithoutArg interface {
	GetList() ([]string, error)
}

type getListWithOneArg interface {
	GetList(string) ([]string, error)
}

type getListWithTwoArgs interface {
	GetList(string, string) ([]string, error)
}

type getListWithThreeArgs interface {
	GetList(string, string, string) ([]string, error)
}

type getListWithFourArgs interface {
	GetList(string, string, string, string) ([]string, error)
}

type getListWithFiveArgs interface {
	GetList(string, string, string, string, string) ([]string, error)
}

type getGeneric struct {
	i      interface{}
	params []string
}

func (o getGeneric) getList() ([]string, error) {
	switch f := o.i.(type) {
	case getListWithoutArg:
		return f.GetList()
	case getListWithOneArg:
		return f.GetList(o.params[0])
	case getListWithTwoArgs:
		return f.GetList(o.params[0], o.params[1])
	case getListWithThreeArgs:
		return f.GetList(o.params[0], o.params[1], o.params[2])
	case getListWithFourArgs:
		return f.GetList(o.params[0], o.params[1], o.params[2], o.params[3])
	case getListWithFiveArgs:
		return f.GetList(o.params[0], o.params[1], o.params[2], o.params[3], o.params[4])
	}
	return nil, fmt.Errorf("unsupported list function %T", o.i)
}

func contains(s []string, e string) bool {
	for _, v := range s {
		if v == e {
			return true
		}
	}
	return false
}

func mapExists(mapString map[string]string, item map[string]interface{}, element string) bool {
	if _, ok := item[element]; ok {
		if _, ok2 := mapString[item[element].(string)]; ok2 {
			return true
		}
	}
	return false
}
