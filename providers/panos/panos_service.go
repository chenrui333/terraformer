// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/xml"
	"errors"
	"fmt"
	"log"

	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type PanosService struct { //nolint
	terraformutils.Service
	client interface{}
	vsys   string
	// The first failed read. InitResources must return it, so that an import
	// never publishes the objects found before or after a failure.
	err error
}

func (p *PanosService) Initialize() error {
	if _, ok := p.Args["vsys"].(string); ok {
		p.vsys = p.Args["vsys"].(string)
	} else {
		return errors.New(p.GetName() + ": " + "vsys name not parsable")
	}

	c, err := connect()
	if err != nil {
		return err
	}

	p.client = c

	return nil
}

// fail records a read that did not complete. Only the first one is reported,
// and later reads do not run.
func (p *PanosService) fail(kind string, err error) {
	if p.err != nil {
		return
	}
	reason := "the device refused the request or did not answer"
	if g, ok := errors.AsType[importreport.Guidance](err); ok {
		reason = string(g)
	}
	p.err = errors.Join(importreport.Guidance(fmt.Sprintf("panos: cannot read %s: %s", kind, reason)), err)
}

// list returns no names for an empty category, which a device reports as an
// object that was not found, and after any failure.
func (p *PanosService) list(kind string, o getGeneric) []string {
	return p.listNames(kind, o.getList)
}

func (p *PanosService) listNames(kind string, get func() ([]string, error)) []string {
	if p.err != nil {
		return nil
	}
	names, err := get()
	if err != nil && !notFound(err) {
		p.fail(kind, err)
	}
	if err != nil {
		return nil
	}
	return names
}

// imported is IsImported in the SDK, which accepts any reply without an error
// code as a member.
func (p *PanosService) imported(list, tmpl, ts, vsys, name string) bool {
	if p.err != nil {
		return false
	}
	var path []string
	if tmpl != "" || ts != "" {
		path = util.TemplateXpathPrefix(tmpl, ts)
	}
	path = append(path, "config", "devices", util.AsEntryXpath([]string{localDevice}), "vsys", util.AsEntryXpath([]string{vsys}),
		"import", "network", list, util.AsMemberXpath([]string{name}))
	_, err := checkedClient{p.client.(util.XapiClient)}.Get(path, nil, nil)
	if err != nil && !notFound(err) {
		p.fail("vsys import list", err)
	}
	return err == nil
}

// unreadable reports whether to leave out a listed object. An object deleted
// after it was listed is not an error.
func (p *PanosService) unreadable(kind, name string, err error) bool {
	switch {
	case p.err != nil:
		return true
	case err == nil:
		return false
	case notFound(err):
		log.Printf("panos: skipping %s %q: deleted during discovery", kind, name)
	default:
		p.fail(kind, err)
	}
	return true
}

// perVsys reports whether kind can exist in the selected vsys. The SDK rejects
// some kinds in the shared location.
func (p *PanosService) perVsys(kind string) bool {
	if p.vsys == "shared" {
		log.Printf("panos: skipping %s: the shared location does not have any", kind)
		p.CountUnread(importreport.ReasonUnavailable, kind)
		return false
	}
	return true
}

// checkedClient validates each reply before pango v0.10.2 parses it. The SDK
// ignores the HTTP status and strips XML tags by position, so a denial page
// from a proxy would otherwise be an empty list.
type checkedClient struct {
	util.XapiClient
}

func (c checkedClient) Get(path, extras, ans interface{}) ([]byte, error) {
	body, err := c.XapiClient.Get(path, extras, nil)
	return checkReply(body, err, ans)
}

func (c checkedClient) Op(req interface{}, vsys string, extras, ans interface{}) ([]byte, error) {
	body, err := c.XapiClient.Op(req, vsys, extras, nil)
	return checkReply(body, err, ans)
}

func checkReply(body []byte, err error, ans interface{}) ([]byte, error) {
	if err != nil {
		return body, err
	}
	var reply struct {
		XMLName xml.Name `xml:"response"`
		Status  string   `xml:"status,attr"`
		Result  *struct {
			Total string `xml:"total-count,attr"`
			Count string `xml:"count,attr"`
		} `xml:"result"`
	}
	if xml.Unmarshal(body, &reply) != nil || reply.Status != "success" || reply.Result == nil {
		return body, importreport.Guidance("the reply is not a PAN-OS response")
	}
	if r := reply.Result; r.Total != "" && r.Count != "" && r.Total != r.Count {
		return body, importreport.Guidance("the device returned an incomplete list")
	}
	if ans != nil {
		err = xml.Unmarshal(body, ans)
	}
	return body, err
}
