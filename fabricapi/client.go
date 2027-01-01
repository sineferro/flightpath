// SPDX-License-Identifier: Apache-2.0

package fabricapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/files/bounded"
)

// MaxAnswer is the most bytes of an answer that is read, which is room for the largest snapshot that a request takes back.
const MaxAnswer = 96 << 20

// ErrAddress is an address in neither of the forms that Dial takes.
var ErrAddress = errors.New("fabricapi: an address is host:port or unix:/path")

var errNotAPI = errors.New("fabricapi: the answer is not the API's")

// Refused is a call that was not done.
type Refused struct {
	Status   int    `json:"-"`
	Reason   string `json:"reason"` // a fixed word, as the API's document has it
	Detail   string `json:"detail"`
	Expected uint64 `json:"expected"` // with "out-of-step", the number that is expected
}

func (r *Refused) Error() string {
	return fmt.Sprintf("fabricapi: refused: %s (%d) %s", r.Reason, r.Status, r.Detail)
}

// Client drives one flightpath serve. It is safe for concurrent use. Each call takes as long as its context lets it. What an
// answer has and this release does not know, a member or a word, is passed over or given as it is.
type Client struct {
	http        http.Client
	base, token string
}

// Dial is a client of the API at an address, with its token. The configuration is for an API with a certificate, nil for one in
// plain text. Nothing is asked yet.
func Dial(address, token string, config *tls.Config) (*Client, error) {
	c := &Client{base: "http://" + address, token: token}
	transport := &http.Transport{TLSClientConfig: config}
	if path, is := strings.CutPrefix(address, "unix:"); is {
		if !strings.HasPrefix(path, "/") {
			return nil, ErrAddress
		}
		c.base = "http://socket"
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", path)
		}
	} else if host, port, err := net.SplitHostPort(address); err != nil || host == "" || strings.Trim(port, "0123456789") != "" {
		return nil, ErrAddress
	}
	if config != nil {
		c.base = "https" + strings.TrimPrefix(c.base, "http")
	}
	// A redirect would take the token to where it says.
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.http = http.Client{Transport: transport, CheckRedirect: stay}
	return c, nil
}

// Close lets go of the connections that are not in use.
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return ErrAddress
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	answer, err := c.http.Do(r)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	text, err := bounded.Read(answer.Body, MaxAnswer)
	if err != nil {
		return fmt.Errorf("fabricapi: the answer: %w", err)
	}
	if answer.StatusCode/100 != 2 {
		no := &Refused{}
		if json.Unmarshal(text, no) != nil || no.Reason == "" {
			return fmt.Errorf("fabricapi: answered with %d", answer.StatusCode)
		}
		no.Status = answer.StatusCode
		return no
	}
	if out != nil && json.Unmarshal(text, out) != nil {
		return errNotAPI
	}
	return nil
}

func ask[T any](ctx context.Context, c *Client, method, path string, in any) (out T, err error) {
	return out, c.call(ctx, method, path, in, &out)
}

// Status is all as it is at one instant.
func (c *Client) Status(ctx context.Context) (Status, error) {
	return ask[Status](ctx, c, http.MethodGet, "/v0/status", nil)
}

// Changes is what happened after the event with a number. Where there is nothing it waits so long, a minute at most.
func (c *Client) Changes(ctx context.Context, after uint64, wait time.Duration) (eventlog.Changes[Event], error) {
	query := url.Values{"after": {strconv.FormatUint(after, 10)}, "wait": {wait.String()}}
	return ask[eventlog.Changes[Event]](ctx, c, http.MethodGet, "/v0/changes?"+query.Encode(), nil)
}

// SetFacts has all facts of a driven run be as said.
func (c *Client) SetFacts(ctx context.Context, f SetFacts) (Set, error) {
	return ask[Set](ctx, c, http.MethodPost, "/v0/facts/set", f)
}

// SetLine has the time of a driven run go by a line.
func (c *Client) SetLine(ctx context.Context, l Line) (Clock, error) {
	return ask[Clock](ctx, c, http.MethodPost, "/v0/clock/line", l)
}

// Fault makes a fault in a network, or mends it.
func (c *Client) Fault(ctx context.Context, f FaultAct) error {
	return c.call(ctx, http.MethodPost, "/v0/networks/fault", f, nil)
}

// PullCable has the cable of a link be out, or in, in a run that is free.
func (c *Client) PullCable(ctx context.Context, link string, out bool) error {
	return c.call(ctx, http.MethodPost, "/v0/facts/path", struct {
		Path string `json:"path"`
		Out  bool   `json:"out"`
	}{link, out}, nil)
}

// SwitchPower switches the power of an enclosure, in a run that is free.
func (c *Client) SwitchPower(ctx context.Context, enclosure string, on bool) error {
	return c.call(ctx, http.MethodPost, "/v0/facts/feed", struct {
		Feed string `json:"feed"`
		On   bool   `json:"on"`
	}{enclosure, on}, nil)
}

type named struct {
	Network string `json:"network"`
}

// Start has a network that failed run again.
func (c *Client) Start(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodPost, "/v0/networks/start", named{name}, nil)
}

// Period ends the period of a network whose cables have a limit, and begins the next.
func (c *Client) Period(ctx context.Context, name string) (Period, error) {
	return ask[Period](ctx, c, http.MethodPost, "/v0/networks/period", named{name})
}

// Hold has nothing move until Release, or for 30 s.
func (c *Client) Hold(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/v0/networks/hold", nil, nil)
}

// Release ends a Hold.
func (c *Client) Release(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/v0/networks/release", nil, nil)
}

// Snapshot is all that there is, to be kept as it is.
func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	return ask[Snapshot](ctx, c, http.MethodPost, "/v0/snapshot", struct{}{})
}

type from struct {
	Snapshot []byte `json:"snapshot"`
}

// Restore makes all as it was in a Snapshot, and gives why the run of that was not valid.
func (c *Client) Restore(ctx context.Context, snapshot []byte) ([]string, error) {
	d, err := ask[Doubted](ctx, c, http.MethodPost, "/v0/restore", from{snapshot})
	return d.Doubts, err
}

// CheckRestore gives the refusal that Restore would give now, and changes nothing.
func (c *Client) CheckRestore(ctx context.Context, snapshot []byte) error {
	return c.call(ctx, http.MethodPost, "/v0/restore/check", from{snapshot}, nil)
}
