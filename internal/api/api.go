// SPDX-License-Identifier: Apache-2.0

// Package api serves the operator API of a site that has networks alone. It decides nothing: what is so and what may be done is
// the site's. The table in calls.go is all that it has, and package operator makes the API and its document of that.
package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/operator"
)

const (
	headerIn = 10 * time.Second
	idleFor  = 2 * time.Minute
	grace    = 2 * time.Second // for the calls under way at the end
)

// Config is what the API is of.
type Config struct {
	Name         string
	Site         *site.Site
	StandIns     map[string][]string // of each kind, what is assumed
	Token        string              // that a driver gives
	Certificates []tls.Certificate   // none for plain text
	Clients      *x509.CertPool      // who signs a client's certificate, nil where it needs none
	Log          *slog.Logger
}

type server struct {
	Config
	run string // another at each start, as the numbers of the events begin anew
}

// Serve answers at l until ctx ends, and closes it. No call is under way any more when it returns.
func Serve(ctx context.Context, l net.Listener, c Config) error {
	group, ctx := held.New(ctx)
	defer group.Wait()
	s := &server{Config: c, run: rand.Text()}
	var calls sync.RWMutex // held for reading by each
	routes := s.api().Handler(c.Token)
	srv := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: headerIn,
		DisableGeneralOptionsHandler: true, // it asks for no token
		IdleTimeout:                  idleFor, ErrorLog: slog.NewLogLogger(c.Log.Handler(), slog.LevelWarn),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.RLock()
			defer calls.RUnlock()
			// Net/http takes a panic for the end of one connection.
			if err := held.Call(func() error { routes.ServeHTTP(w, r); return nil }); err != nil {
				group.Fail(err)
				panic(http.ErrAbortHandler)
			}
		})}
	defer func() {
		group.End()
		calls.Lock()
		defer calls.Unlock()
	}()
	over := make(chan struct{})
	group.Go(func() {
		defer close(over)
		<-ctx.Done()
		limited, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		if srv.Shutdown(limited) != nil {
			srv.Close()
		}
	})
	serve := srv.Serve
	if len(c.Certificates) > 0 {
		srv.TLSConfig = &tls.Config{Certificates: c.Certificates, MinVersion: tls.VersionTLS12}
		if c.Clients != nil {
			srv.TLSConfig.ClientAuth, srv.TLSConfig.ClientCAs = tls.RequireAndVerifyClientCert, c.Clients
		}
		serve = func(l net.Listener) error { return srv.ServeTLS(l, "", "") }
	}
	if err := serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-over
	return group.Err()
}

// reasons are the words of the refusals, each with its status and what it says to a client.
var reasons = map[string]operator.Reason{
	"bad-body": {Status: http.StatusBadRequest, Text: "The call is not as it is to be: a member is missing, unknown or of " +
		"another type, or a value is out of its range or no word, instant, length of time or whole path that the call knows."},
	"invalid":       {Status: http.StatusBadRequest, Text: "There is nothing of that name."},
	"no-entry":      {Status: http.StatusBadRequest, Text: "This run has given no act that number."},
	"past":          {Status: http.StatusBadRequest, Text: "The instant has passed."},
	"no-act":        {Status: http.StatusBadRequest, Text: "There is no such act, or it is none that can wait."},
	"not-snapshot":  {Status: http.StatusBadRequest, Text: "The file is broken, or is no snapshot."},
	"other-version": {Status: http.StatusBadRequest, Text: "The snapshot is of another version of the format."},
	"no-file":       {Status: http.StatusNotFound, Text: "No file can be read there, or none can be made."},
	"not-pending":   {Status: http.StatusConflict, Text: "The act is under way, or was done, refused or taken back."},
	"other-run":     {Status: http.StatusConflict, Text: "The status that is accepted is of an earlier run."},
	"conflict":      {Status: http.StatusConflict, Text: "The port has another plug."},
	"no-limit":      {Status: http.StatusConflict, Text: "The network's cables have no limit."},
	"no-fault":      {Status: http.StatusConflict, Text: "The network has no fault of this kind."},
	"no-manager":    {Status: http.StatusConflict, Text: "The subnet manager is not running."},
	"no-partition":  {Status: http.StatusConflict, Text: "The network has no partition of this P_Key."},
	"no-switch":     {Status: http.StatusConflict, Text: "The network has no switch of this name with power."},
	"no-api":        {Status: http.StatusConflict, Text: "The network serves no API, or its enclosure has no power."},
	"network-down":  {Status: http.StatusConflict, Text: "The network is not up."},
	"not-ended":     {Status: http.StatusConflict, Text: "What the network ran has not ended yet. Ask again."},
	"exists":        {Status: http.StatusConflict, Text: "There is a file of that name."},
	"other-site":    {Status: http.StatusConflict, Text: "The snapshot is of other networks or cables."},
	"half-restored": {Status: http.StatusConflict, Text: "A fault or the partitions of a network are not as in the snapshot, " +
		"and all else is. The event says which."},
	"not-written": {Status: http.StatusInternalServerError, Text: "The file cannot be written, as on a full disk."},
	"no-answer":   {Status: http.StatusBadGateway, Text: "A network did not answer in 10 s. The act may have been done."},
	"not-started": {Status: http.StatusBadGateway, Text: "The network failed again. The status has why."},
	"stopping":    {Status: http.StatusServiceUnavailable, Text: "The program is being stopped."},
}

func refusals(words ...string) (all []operator.Reason) {
	for _, word := range words {
		r := reasons[word]
		r.Word = word
		all = append(all, r)
	}
	return all
}

func refused(word string) operator.Refusal {
	return operator.Refusal{Status: reasons[word].Status, Reason: word}
}

func refuse(err error) huma.StatusError {
	return refused(site.Reason(err))
}
