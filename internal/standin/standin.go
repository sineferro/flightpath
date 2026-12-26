// SPDX-License-Identifier: Apache-2.0

// Package standin stands in, in tests, for the BMC of a compute node, for ibsim and OpenSM.
package standin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// BMC answers Redfish for one compute node, with a login.
type BMC struct {
	File string // that names it, as gpuid.File reads one

	mu     sync.Mutex
	bodies map[string]string
}

// NewBMC serves a system with the processors given, the Id and the body's further members of each, until the test ends.
func NewBMC(t *testing.T, enclosure string, processors map[string]string) *BMC {
	b := &BMC{File: filepath.Join(t.TempDir(), "bmcs"), bodies: map[string]string{
		"/redfish/v1/Systems":      members("/redfish/v1/Systems/none", "/redfish/v1/Systems/s"),
		"/redfish/v1/Systems/none": `{}`,
		"/redfish/v1/Systems/s":    `{"Processors":{"@odata.id":"/redfish/v1/Systems/s/Processors"}}`,
	}}
	var paths []string
	for id, more := range processors {
		path := "/redfish/v1/Systems/s/Processors/" + id
		paths = append(paths, path)
		b.bodies[path] = fmt.Sprintf(`{"Id":%q%s}`, id, more)
	}
	b.bodies["/redfish/v1/Systems/s/Processors"] = members(paths...)
	srv := httptest.NewTLSServer(http.HandlerFunc(b.serve))
	t.Cleanup(srv.Close)
	file := fmt.Sprintf(`[{"name":"other","bmcs":[]},{"name":%q,"bmcs":[{"redfish":%q,"user":"u","password":"p"}]}]`,
		enclosure, srv.Listener.Addr())
	if err := os.WriteFile(b.File, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

func members(paths ...string) string {
	var all []string
	for _, p := range paths {
		all = append(all, fmt.Sprintf(`{"@odata.id":%q}`, p))
	}
	return `{"Members":[` + strings.Join(all, ",") + `]}`
}

// GPU is the members of a GPU's Processor with a fabric id.
func GPU(id string) string {
	return fmt.Sprintf(`,"Oem":{"Nvidia":{"MNNVLinkTopology":{"IBGUID":%q}}}`, id)
}

// Set changes the body at a path, "" for an error.
func (b *BMC) Set(path, body string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bodies[path] = body
}

func (b *BMC) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	user, password, _ := r.BasicAuth()
	body := b.bodies[r.URL.Path]
	if user != "u" || password != "p" || body == "" {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	fmt.Fprint(w, body)
}
