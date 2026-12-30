// SPDX-License-Identifier: Apache-2.0

// Package gpuid reads the fabric ids of the GPUs of compute nodes from their BMCs, by Redfish.
package gpuid

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/libhootl/files/bounded"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

var (
	errRead    = errors.New("gpuid: the BMC gave no answer that can be used")
	errLogin   = errors.New("gpuid: the BMC refuses the login")
	errMissing = errors.New("gpuid: the BMC does not give every GPU an id")
)

const (
	maxAnswer    = 4 << 20
	answerLimit  = 5 * time.Second
	readLimit    = time.Minute // of all of one BMC
	firstPause   = time.Second
	longestPause = 10 * time.Second
)

// Reader reads the ids of an enclosure's GPUs in each run of it, until it has them all.
type Reader struct {
	bmcs func(enclosure string) (BMC, error)
	gpu  *regexp.Regexp
	http http.Client
	log  *slog.Logger

	mu   sync.Mutex
	read map[string]found
}

type found struct {
	run fabric.Run
	ids map[string]uint64 // never changed, only replaced
}

// New takes what gives an enclosure's BMC, which it is asked for before each read, as a node that starts again has other
// addresses, and what the Id of a GPU's Processor is like. The first group of gpu is the GPU's name.
func New(bmcs func(enclosure string) (BMC, error), gpu *regexp.Regexp, log *slog.Logger) *Reader {
	// A BMC signs its own certificate.
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // as said
	// A redirect would take the login to where it says.
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Reader{bmcs: bmcs, gpu: gpu, log: log, read: map[string]found{},
		http: http.Client{Transport: transport, CheckRedirect: stay, Timeout: answerLimit}}
}

// Of is the ids that were read in a run of an enclosure, by the GPU's name. It is not to be changed.
func (r *Reader) Of(enclosure string, run fabric.Run) map[string]uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f := r.read[enclosure]; f.run == run {
		return f.ids
	}
	return nil
}

// Follow reads the ids of the GPUs that gpus names in a state, by enclosure, until ctx ends. An enclosure is read when it is
// first there and at each new run, one read of it at a time.
func (r *Reader) Follow(ctx context.Context, src fabric.Source, gpus func(fabric.State) map[string][]string) {
	all, ctx := held.New(ctx)
	defer all.Wait()
	defer all.End()
	type reading struct {
		run  fabric.Run
		stop func()
	}
	under := map[string]reading{}
	for {
		state, changed := src.State()
		for enclosure, names := range gpus(state) {
			run := state.Enclosures[enclosure].Run
			last, ok := under[enclosure]
			if ok && last.run == run {
				continue
			}
			if ok {
				last.stop()
			}
			ctx, cancel := context.WithCancel(ctx)
			ended := make(chan struct{})
			under[enclosure] = reading{run, func() { cancel(); <-ended }}
			all.Go(func() { defer close(ended); r.readAll(ctx, enclosure, run, names) })
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// readAll reads until every GPU of names has an id.
func (r *Reader) readAll(ctx context.Context, enclosure string, run fabric.Run, names []string) {
	said := ""
	for pause := firstPause; ; pause = min(2*pause, longestPause) {
		ids, err := r.ask(ctx, enclosure)
		if ctx.Err() != nil {
			return
		}
		if r.keep(enclosure, run, ids, names) {
			return
		}
		if err = cmp.Or(err, errMissing); err.Error() != said {
			r.log.Warn("ids of GPUs are not read, and are tried again", "enclosure", enclosure, "error", err)
			said = err.Error()
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return
		}
	}
}

// keep adds the ids that were read of the GPUs of names to those that an earlier try of the run gave, and says whether each of
// them has one now.
func (r *Reader) keep(enclosure string, run fabric.Run, ids map[string]uint64, names []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := map[string]uint64{}
	if f := r.read[enclosure]; f.run == run {
		maps.Copy(all, f.ids)
	}
	missing := false
	for _, name := range names {
		if id := ids[name]; id != 0 {
			all[name] = id
		}
		missing = missing || all[name] == 0
	}
	r.read[enclosure] = found{run, all}
	return !missing
}

// BMC is where one answers, as host:port, and its login.
type BMC struct{ Redfish, User, Password string }

type link struct {
	ID string `json:"@odata.id"`
}

type collection struct{ Members []link }

// ask gives the ids that it got, and the first error if it did not get to all that the BMC has.
func (r *Reader) ask(ctx context.Context, enclosure string) (map[string]uint64, error) {
	b, err := r.bmcs(enclosure)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	defer r.http.CloseIdleConnections()
	ids := map[string]uint64{}
	var systems collection
	err = r.get(ctx, b, "/redfish/v1/Systems", &systems)
	for _, s := range systems.Members {
		var system struct{ Processors link }
		err = cmp.Or(err, r.get(ctx, b, s.ID, &system))
		if system.Processors.ID == "" {
			continue
		}
		var processors collection
		err = cmp.Or(err, r.get(ctx, b, system.Processors.ID, &processors))
		for _, p := range processors.Members {
			var body processor
			err = cmp.Or(err, r.get(ctx, b, p.ID, &body))
			if name := r.gpu.FindStringSubmatch(body.ID); name != nil && body.id() != 0 {
				ids[name[1]] = body.id()
			}
		}
	}
	return ids, err
}

type processor struct {
	ID  string `json:"Id"`
	Oem struct {
		Nvidia struct {
			MNNVLinkTopology struct{ IBGUID string }
		}
	}
}

// id is 0 where the Processor has none.
func (p processor) id() uint64 {
	text := strings.ToLower(p.Oem.Nvidia.MNNVLinkTopology.IBGUID)
	id, err := strconv.ParseUint(strings.TrimPrefix(text, "0x"), 16, 64)
	if err != nil {
		return 0
	}
	return id
}

// ErrNoBMC is an enclosure whose BMC nobody told.
var ErrNoBMC = errors.New("gpuid: no BMC of the enclosure is told")

var errFile = errors.New("gpuid: the file of the BMCs is not a JSON list of enclosures")

// File has the BMCs that a file names: a JSON list of enclosures, each with its name and its bmcs, and of each BMC redfish, which
// is its host:port, user and password:
//
//	[{"name": "tray-1", "bmcs": [{"redfish": "192.0.2.11:443", "user": "admin", "password": "secret"}]}]
//
// The ids are read from the first BMC of an enclosure. Other keys are passed over. The file is read anew for each read of a BMC,
// so it may come later or change.
func File(file string) func(enclosure string) (BMC, error) {
	return func(enclosure string) (BMC, error) {
		b, err := os.ReadFile(file)
		if err != nil {
			return BMC{}, err
		}
		var all []struct {
			Name string
			BMCs []BMC
		}
		if json.Unmarshal(b, &all) != nil { // its error may quote the file
			return BMC{}, errFile
		}
		for _, e := range all {
			if e.Name == enclosure && len(e.BMCs) > 0 {
				return e.BMCs[0], nil
			}
		}
		return BMC{}, ErrNoBMC
	}
}

// at is the URL of an @odata.id on a BMC. One that names a host is refused: the login goes to the BMC alone.
func (b BMC) at(id string) (string, error) {
	u, err := url.Parse(id)
	if err != nil || u.Host != "" || u.User != nil || !strings.HasPrefix(id, "/") {
		return "", errRead
	}
	u.Scheme, u.Host = "https", b.Redfish
	return u.String(), nil
}

func (r *Reader) get(ctx context.Context, b BMC, id string, out any) error {
	at, err := b.at(id)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return errRead
	}
	req.SetBasicAuth(b.User, b.Password)
	resp, err := r.http.Do(req)
	if err != nil {
		return errRead
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errLogin
	}
	if resp.StatusCode != http.StatusOK {
		return errRead
	}
	if text, err := bounded.Read(resp.Body, maxAnswer); err != nil || json.Unmarshal(text, out) != nil {
		return errRead
	}
	return nil
}
