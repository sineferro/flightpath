// SPDX-License-Identifier: Apache-2.0

// Package ufm serves the partitions of an InfiniBand fabric by the part of UFM's REST API that NVIDIA's infra-controller uses.
// It keeps nothing: the ports are the fabric's, and the partitions the subnet's.
package ufm

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/internal/partition"
)

const (
	root = "/ufmRestV3/"

	maxBody  = 1 << 20 // that of every port which ibsim has room for is a tenth
	headerIn = 10 * time.Second
	bodyIn   = 30 * time.Second
	idleFor  = 2 * time.Minute
)

// Server answers for one fabric.
type Server struct {
	Site    fabric.Source
	Manager string // the enclosure that it lives in
	Fabric  interface {
		Ports(context.Context) ([]infiniband.Port, error)
		Managed() error // nil where the partitions can be put in force
	}
	Partitions   *partition.Subnet
	Token        string            // what follows Basic in a request's Authorization, as it is
	Certificates []tls.Certificate // none for plain text
	Version      string            // of UFM, to be told
	Log          *slog.Logger
}

// Serve answers at l until ctx ends. Then it closes l and every connection, and no call is under way when it returns.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	group, ctx := held.New(ctx)
	var calls sync.RWMutex // held for reading by each
	srv := s.http(ctx)
	handler := srv.Handler
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.RLock()
		defer calls.RUnlock()
		// Net/http takes a panic for the end of one connection.
		err := held.Call(func() error { handler.ServeHTTP(w, r); return nil })
		if p, ok := errors.AsType[*held.Panic](err); ok {
			if p.Value != http.ErrAbortHandler {
				group.Fail(p)
			}
			panic(http.ErrAbortHandler)
		}
	})
	defer func() {
		group.End()
		srv.Close()
		calls.Lock()
		defer calls.Unlock()
	}()
	defer group.After(ctx, func() { srv.Close() })()
	serve := srv.Serve
	if len(s.Certificates) > 0 {
		srv.TLSConfig = &tls.Config{Certificates: s.Certificates, MinVersion: tls.VersionTLS12}
		serve = func(l net.Listener) error { return srv.ServeTLS(l, "", "") }
	}
	if err := serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return group.Err()
}

func (s *Server) http(ctx context.Context) *http.Server {
	return &http.Server{Handler: s.handler(), BaseContext: func(net.Listener) context.Context { return ctx },
		DisableGeneralOptionsHandler: true, // it asks for no credentials
		ReadHeaderTimeout:            headerIn, IdleTimeout: idleFor,
		ErrorLog: slog.NewLogLogger(s.Log.Handler(), slog.LevelWarn)}
}

// call is a request as far as it is read.
type call struct {
	ctx   context.Context
	pkey  string // of the path
	query url.Values
	body  []byte
}

// refusal is a call that comes to nothing, as it is answered.
type refusal struct {
	status int
	// What is wrong, for people. It is no fixed text.
	Why string `json:"error"`
}

func (r *refusal) Error() string { return "ufm: " + r.Why }

func bad(why string) error { return &refusal{http.StatusBadRequest, why} }

// handler refuses what it does not know, a parameter of a known path too, so that nothing is passed over in silence.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	for _, route := range s.routes() {
		mux.HandleFunc(route.method+" "+root+route.path, func(w http.ResponseWriter, r *http.Request) {
			c, err := read(w, r, route.params)
			var v any
			if err == nil {
				v, err = route.do(c)
			}
			s.answer(w, v, err)
		})
	}
	nothing := func(w http.ResponseWriter, _ *http.Request) {
		s.answer(w, nil, &refusal{http.StatusNotFound, "there is no such call"})
	}
	mux.HandleFunc("/", nothing)
	want := []byte("Basic " + s.Token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// To return would be to answer 200. The context ends with the server, before its connections do.
		if r.Context().Err() != nil {
			panic(http.ErrAbortHandler)
		}
		s.powered()
		switch {
		case subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1:
			w.Header().Set("WWW-Authenticate", "Basic")
			s.answer(w, nil, &refusal{http.StatusUnauthorized, "the token is not the one of this server"})
		// The routes would take HEAD for GET, and lead a path as resources//pkeys to another.
		case r.Method == http.MethodHead || path.Clean(r.URL.Path) != r.URL.Path:
			nothing(w, r)
		default:
			mux.ServeHTTP(w, r)
		}
	})
}

// powered does nothing and answers nothing between the end of the manager's power and that of its connections.
func (s *Server) powered() {
	if state, _ := s.Site.State(); !state.Enclosures[s.Manager].Powered {
		panic(http.ErrAbortHandler)
	}
}

func read(w http.ResponseWriter, r *http.Request, params []param) (call, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return call{}, bad("the query cannot be read")
	}
	for name, values := range query {
		if !slices.ContainsFunc(params, func(p param) bool { return p.name == name }) || len(values) != 1 {
			return call{}, bad("the query has what this call does not take")
		}
	}
	// The limit is of the body alone, as OpenSM or ibsim may take long to answer. A connection without limits has none to set.
	limits := http.NewResponseController(w)
	limits.SetReadDeadline(time.Now().Add(bodyIn)) //nolint:errcheck // as said
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	limits.SetReadDeadline(time.Time{}) //nolint:errcheck // as said
	if _, long := errors.AsType[*http.MaxBytesError](err); long {
		return call{}, &refusal{http.StatusRequestEntityTooLarge, "the body is too long"}
	}
	if err != nil {
		return call{}, bad("the body does not come")
	}
	return call{r.Context(), r.PathValue("pkey"), query, body}, nil
}

func (s *Server) answer(w http.ResponseWriter, v any, err error) {
	s.powered()
	status := http.StatusOK
	if err != nil {
		no := refused(err)
		status, v = no.status, no
	}
	b, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		panic(err) // it has nothing that JSON has not
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b) //nolint:errcheck // the client may have gone
}

// refused is an error as it is answered. What is left without a status of its own is the disk or the subnet
// manager, which may do it later.
func refused(err error) *refusal {
	if no, ok := errors.AsType[*refusal](err); ok {
		return no
	}
	status := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, partition.ErrPort), errors.Is(err, partition.ErrUnknown):
		status = http.StatusNotFound
	case errors.Is(err, partition.ErrKey), errors.Is(err, partition.ErrEmpty):
		status = http.StatusBadRequest
	case errors.Is(err, partition.ErrFull):
		status = http.StatusConflict
	}
	return &refusal{status, err.Error()}
}
