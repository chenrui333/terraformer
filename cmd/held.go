// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bufio"
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// heldPlans keeps resources of checked scopes in one unnamed temporary file. It
// can contain credentials. The system frees it when the process ends in any way.
type heldPlans struct {
	file *os.File
	size int64
}

type heldPart struct{ offset, length int64 }

// heldResource adds what saved plans leave out on purpose.
type heldResource struct {
	Resource *terraformutils.Resource
	Private  []byte
	Identity *tfcompat.ResourceIdentity
}

// store writes one line with the name of each service and one line with each
// of its resources.
func (h *heldPlans) store(services map[string][]terraformutils.Resource) (heldPart, error) {
	if h.file == nil {
		file, err := openHeldFile(os.TempDir())
		if err != nil {
			return heldPart{}, err
		}
		h.file = file
	}
	part := heldPart{offset: h.size}
	out := bufio.NewWriterSize(io.NewOffsetWriter(h.file, h.size), 1<<16)
	count := &countingWriter{w: out}
	enc := json.NewEncoder(count)
	for _, name := range slices.Sorted(maps.Keys(services)) {
		rows := services[name]
		if err := enc.Encode(heldService{name, len(rows)}); err != nil {
			return part, err
		}
		for i := range rows {
			r := &rows[i]
			if err := enc.Encode(heldResource{r, r.InstanceState.Private, r.InstanceState.Identity}); err != nil {
				return part, err
			}
		}
	}
	part.length = count.n
	h.size += count.n
	return part, out.Flush()
}

type heldService struct {
	Name  string
	Count int
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func (h *heldPlans) load(part heldPart) (map[string][]terraformutils.Resource, error) {
	dec := json.NewDecoder(io.NewSectionReader(h.file, part.offset, part.length))
	dec.UseNumber()
	services := map[string][]terraformutils.Resource{}
	for {
		var service heldService
		if err := dec.Decode(&service); err == io.EOF {
			return services, nil
		} else if err != nil {
			return nil, err
		}
		rows := make([]terraformutils.Resource, service.Count)
		for i := range rows {
			held := heldResource{Resource: &rows[i]}
			if err := dec.Decode(&held); err != nil {
				return nil, err
			}
			rows[i].InstanceState.Private, rows[i].InstanceState.Identity = held.Private, held.Identity
		}
		services[service.Name] = rows
	}
}

func (h *heldPlans) close() error {
	if h.file == nil {
		return nil
	}
	file := h.file
	h.file = nil
	return file.Close()
}
