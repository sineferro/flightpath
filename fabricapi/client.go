// SPDX-License-Identifier: Apache-2.0

package fabricapi

import (
	"context"
	"crypto/tls"
	"net/http"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock/duration"
)

const (
	// MaxAnswer is the most bytes of an answer that is read, which is room for the largest snapshot that a request takes back.
	MaxAnswer = 96 << 20
	// callLimit is the most time for a call whose context has no deadline: a hold alone may have it wait for 30 s.
	callLimit = time.Minute
)

// Refused is a call that was not done.
type Refused = client.Refusal

// Client drives one flightpath serve. It is safe for concurrent use. Each call takes as long as its context lets it, or a minute
// without a deadline. What an answer has and this release does not know, a member or a word, is passed over or given as it is.
type Client struct{ api *client.Client }

// Dial is a client of the API at an address, as the ready line has it: http://host:port, https://host:port or unix:/path. The
// token is asked for at each request. The configuration is for an API with a certificate, nil to trust what the system trusts.
// Nothing is asked yet.
func Dial(address string, token func() string, config *tls.Config) (*Client, error) {
	api, err := client.Dial(client.Config{Address: address, Token: token, TLS: config, MaxAnswer: MaxAnswer})
	if err != nil {
		return nil, err
	}
	return &Client{api}, nil
}

// Close lets go of the connections that are not in use.
func (c *Client) Close() { c.api.Close() }

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	return c.api.Do(ctx, client.Call{Method: method, Path: path, Body: in, Limit: callLimit}, out)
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
	return client.Changes[eventlog.Changes[Event]](ctx, c.api, "/v0/changes", after, wait)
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

// MovePlug has the plug of a link's other end be in a port, as 'enclosure/port', in a run that is free.
func (c *Client) MovePlug(ctx context.Context, link, to string) error {
	return c.call(ctx, http.MethodPost, "/v0/facts/link", struct {
		Link string `json:"link"`
		To   string `json:"to"`
	}{link, to}, nil)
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

// Schedule is the acts that are under way or wait.
func (c *Client) Schedule(ctx context.Context) (Schedule, error) {
	return ask[Schedule](ctx, c, http.MethodGet, "/v0/schedule", nil)
}

// Later has an act done after a time of the site, and gives the number of it. The name is the act's path with dashes, as
// "networks-fault", and the body what that takes, as a FaultAct. A run that is driven refuses acts on cables and power.
func (c *Client) Later(ctx context.Context, act string, body any, after time.Duration) (id int, err error) {
	due, err := ask[struct {
		ID int `json:"id"`
	}](ctx, c, http.MethodPost, "/v0/schedule/add", struct {
		Act   string            `json:"act"`
		Body  any               `json:"body"`
		After duration.Duration `json:"after"`
	}{act, body, duration.Of(after)})
	return due.ID, err
}

// TakeBack has an act that waits not be done.
func (c *Client) TakeBack(ctx context.Context, id int) error {
	return c.call(ctx, http.MethodPost, "/v0/schedule/clear", struct {
		ID int `json:"id"`
	}{id}, nil)
}

// Accept takes the run as it was in a Status, by the Run and the Seq of that, and gives whether it is valid now.
func (c *Client) Accept(ctx context.Context, run string, seq uint64) (Validity, error) {
	return ask[Validity](ctx, c, http.MethodPost, "/v0/accept", struct {
		Run string `json:"run"`
		Seq uint64 `json:"seq"`
	}{run, seq})
}

// Hold has nothing move until Release, or for 30 s. A run that is held refuses it as driven.Held.
func (c *Client) Hold(ctx context.Context) (Hold, error) {
	return ask[Hold](ctx, c, http.MethodPost, "/v0/networks/hold", nil)
}

// Release ends a Hold by its ID. It is refused as driven.NotHeld where that was over before.
func (c *Client) Release(ctx context.Context, hold string) error {
	return c.call(ctx, http.MethodPost, "/v0/networks/release", struct {
		ID string `json:"id"`
	}{hold}, nil)
}

// Snapshot is all that there is, to be kept as it is. It is taken under the Hold with the ID that is given, or is refused as
// driven.NotHeld. "" is for who saves this program alone.
func (c *Client) Snapshot(ctx context.Context, hold string) (Snapshot, error) {
	return ask[Snapshot](ctx, c, http.MethodPost, "/v0/snapshot", struct {
		Hold string `json:"hold,omitempty"`
	}{hold})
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
