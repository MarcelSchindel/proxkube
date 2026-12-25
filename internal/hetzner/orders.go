package hetzner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Order states in the ledger.
const (
	orderSending  = "sending"  // written before the request leaves; still there later = outcome unknown
	orderUnclear  = "unclear"  // no usable answer, the order may or may not exist
	orderPlaced   = "placed"   // Hetzner confirmed it
	orderRejected = "rejected" // Hetzner refused it
	orderNotFound = "not placed"
)

// Record is one order this computer has sent.
type Record struct {
	Time        time.Time  `json:"time"`
	State       string     `json:"state"`
	Market      bool       `json:"market"`
	Product     string     `json:"product"`
	Name        string     `json:"name"`
	Location    string     `json:"location"`
	Monthly     float64    `json:"monthly"`
	Setup       float64    `json:"setup"`
	Hourly      float64    `json:"hourly,omitempty"`
	Currency    string     `json:"currency,omitempty"`
	Ended       *time.Time `json:"ended,omitempty"` // first seen missing from the account
	Transaction string     `json:"transaction,omitempty"`
	Status      string     `json:"status,omitempty"` // Robot: "in process", "ready", "cancelled"
	Server      int        `json:"server,omitempty"`
	IP          string     `json:"ip,omitempty"`
	Provisioned bool       `json:"provisioned,omitempty"` // setup has run once; no longer "empty and new"
	// KeepHours > 0: cancel the server automatically that long after the delivery (or after the change).
	KeepHours   float64    `json:"keepHours,omitempty"`
	CancelAt    *time.Time `json:"cancelAt,omitempty"`
	CancelDone  bool       `json:"cancelDone,omitempty"`
	CancelError string     `json:"cancelError,omitempty"` // why the last attempt failed
}

// Transaction is Robot's view of an order.
type Transaction struct {
	ID      string    `json:"id"`
	Date    time.Time `json:"date"`
	Status  string    `json:"status"`
	Server  int       `json:"server_number"`
	IP      string    `json:"server_ip"`
	Product struct {
		ID   json.RawMessage `json:"id"`
		Name string          `json:"name"`
	} `json:"product"`
}

// OrderRequest describes what the user saw and agreed to.
type OrderRequest struct {
	Market   bool
	Product  string
	Location string
	// Confirm is what the user typed: Offer.Confirm.
	Confirm string
	// Monthly and Setup are the totals the user was shown; a higher current price stops the order.
	Monthly, Setup float64
	// Hourly is checked as well when the user was shown it.
	Hourly float64
	// Test sends the order with test=true: Hetzner checks it but does not process it.
	Test bool
	// Another allows a second order while an earlier one is still being delivered.
	Another bool
	// KeepHours > 0 plans the cancellation that long after the delivery.
	KeepHours float64
	PublicKey string
}

// ErrUnclear blocks new orders until the outcome of an earlier one is known.
var ErrUnclear = errors.New("an earlier order got no clear answer from Hetzner – check it with 'proxkube hetzner orders' before ordering again")

// Orders places orders and remembers them in a file on this computer.
type Orders struct {
	Client *Client
	Path   string
}

// DefaultLedgerPath is where orders are remembered.
func DefaultLedgerPath() string {
	return filepath.Join(os.Getenv("HOME"), ".config", "proxkube", "hetzner-orders.json")
}

func (o *Orders) load() ([]Record, error) {
	b, err := os.ReadFile(o.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r []Record
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", o.Path, err)
	}
	return r, nil
}

func (o *Orders) save(r []Record) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(o.Path), 0o700); err != nil {
		return err
	}
	tmp := o.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, o.Path)
}

// lock keeps two proxkube processes from ordering at the same time.
func (o *Orders) lock() (func(), error) {
	if err := os.MkdirAll(filepath.Dir(o.Path), 0o700); err != nil {
		return nil, err
	}
	name := o.Path + ".lock"
	if st, err := os.Stat(name); err == nil && time.Since(st.ModTime()) > 10*time.Minute {
		_ = os.Remove(name) // left over from a crash; the ledger still knows about its order
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("another order is running (%s)", name)
	}
	_ = f.Close()
	return func() { _ = os.Remove(name) }, nil
}

// check compares what the user agreed to with the current offer.
func (r OrderRequest) check(cur Offer) error {
	switch {
	case r.KeepHours < 0 || r.KeepHours > MaxKeepHours:
		return fmt.Errorf("the time until the cancellation must be between 0 and %d hours", MaxKeepHours)
	case cur.Unsuitable != "":
		return fmt.Errorf("%s cannot be used: %s", cur.Name, cur.Unsuitable)
	case !sameName(strings.TrimPrefix(strings.TrimSpace(r.Confirm), "#"), cur.Confirm):
		return fmt.Errorf("confirmation does not match: type %q", cur.Confirm)
	case r.Hourly > 0 && cur.Hourly > r.Hourly+0.00004:
		return fmt.Errorf("the hourly price has changed to %.4f (you agreed to %.4f) – nothing was ordered", cur.Hourly, r.Hourly)
	case cur.Monthly > r.Monthly+0.004 || cur.Setup > r.Setup+0.004:
		return fmt.Errorf("the price has changed: %.2f per month and %.2f setup (you agreed to %.2f and %.2f) – nothing was ordered",
			cur.Monthly, cur.Setup, r.Monthly, r.Setup)
	}
	return nil
}

func sameName(a, b string) bool {
	return strings.TrimSpace(b) != "" && strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// Place checks the order against the current offer and sends it once. The
// returned record is also stored; test orders are not stored.
func (o *Orders) Place(ctx context.Context, r OrderRequest) (Record, error) {
	unlock, err := o.lock()
	if err != nil {
		return Record{}, err
	}
	defer unlock()

	ledger, err := o.load()
	if err != nil {
		return Record{}, err
	}
	if !r.Test {
		if err := mayOrder(ledger, r); err != nil {
			return Record{}, err
		}
	}
	cur, err := o.Client.Offer(ctx, r.Market, r.Product, r.Location)
	if err != nil {
		return Record{}, err
	}
	if err := r.check(cur); err != nil {
		return Record{}, err
	}
	fp, err := o.Client.EnsureKey(ctx, r.PublicKey)
	if err != nil {
		return Record{}, err
	}
	rec := Record{
		Time: o.Client.Now(), State: orderSending, Market: r.Market, Product: cur.ID, Name: cur.Name,
		Location: cur.Location, Monthly: cur.Monthly, Setup: cur.Setup, Hourly: cur.Hourly, Currency: cur.Currency, KeepHours: r.KeepHours,
	}
	form := url.Values{"product_id": {cur.ID}, "authorized_key[]": {fp}, "dist": {"Rescue system"}, "addon[]": {ipv4Addon}}
	if !r.Market {
		form.Set("location", cur.Location)
	}
	if r.Test {
		form.Set("test", "true")
		t, err := o.Client.sendOrder(ctx, r.Market, form)
		if err != nil {
			return Record{}, err
		}
		rec.State, rec.Transaction, rec.Status = "test", t.ID, t.Status
		return rec, nil
	}

	// Remember the order before it leaves. If the answer never arrives, this
	// entry is what stops a second order.
	if err := o.save(append(ledger, rec)); err != nil {
		return Record{}, fmt.Errorf("cannot remember the order, so nothing was ordered: %w", err)
	}
	t, sendErr := o.Client.sendOrder(ctx, r.Market, form)
	var ae *APIError
	switch {
	case sendErr == nil && t.ID != "":
		rec.State, rec.Transaction, rec.Status, rec.Server, rec.IP = orderPlaced, t.ID, t.Status, t.Server, t.IP
		rec.startKeepTime(o.Client.Now())
	case errors.As(sendErr, &ae) && ae.Status/100 == 4:
		rec.State = orderRejected
	default:
		rec.State = orderUnclear
		sendErr = fmt.Errorf("%w (%v)", ErrUnclear, sendErr) //nolint:errorlint // one wrapped error is enough
	}
	if err := o.save(append(ledger, rec)); err != nil && sendErr == nil {
		return rec, fmt.Errorf("order %s was placed but could not be stored: %w", rec.Transaction, err)
	}
	return rec, sendErr
}

func mayOrder(ledger []Record, r OrderRequest) error {
	for _, l := range ledger {
		switch {
		case l.State == orderSending || l.State == orderUnclear:
			return ErrUnclear
		case l.State != orderPlaced:
		case l.Market && r.Market && l.Product == r.Product:
			return fmt.Errorf("server %s has already been ordered (order %s)", l.Product, l.Transaction)
		case l.Status == "in process" && !r.Another:
			return fmt.Errorf("order %s (%s) is still being delivered – add --another if you really want a second server", l.Transaction, l.Name)
		}
	}
	return nil
}

func transactionPath(market bool) string {
	if market {
		return "/order/server_market/transaction"
	}
	return "/order/server/transaction"
}

type transactionDoc struct {
	Transaction Transaction `json:"transaction"`
}

func (c *Client) sendOrder(ctx context.Context, market bool, form url.Values) (Transaction, error) {
	var raw transactionDoc
	err := c.call(ctx, http.MethodPost, transactionPath(market), form, &raw)
	return raw.Transaction, err
}

// Transactions lists the orders of the last 30 days as Robot sees them.
func (c *Client) Transactions(ctx context.Context, market bool) ([]Transaction, error) {
	var raw []transactionDoc
	if err := c.call(ctx, http.MethodGet, transactionPath(market), nil, &raw); err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Transaction, 0, len(raw))
	for _, t := range raw {
		out = append(out, t.Transaction)
	}
	return out, nil
}

// Refresh compares the remembered orders with Robot: it updates their status
// and settles orders whose answer got lost.
func (o *Orders) Refresh(ctx context.Context) ([]Record, error) {
	unlock, err := o.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	ledger, err := o.load()
	if err != nil || len(ledger) == 0 {
		return ledger, err
	}
	lists := map[bool][]Transaction{}
	for _, l := range ledger {
		if _, done := lists[l.Market]; done || !l.open() {
			continue
		}
		if lists[l.Market], err = o.Client.Transactions(ctx, l.Market); err != nil {
			return nil, err
		}
	}
	known := map[string]bool{}
	for _, l := range ledger {
		known[l.Transaction] = true
	}
	for i := range ledger {
		if ledger[i].open() {
			ledger[i].settle(lists[ledger[i].Market], known, o.Client.Now())
		}
	}
	return ledger, o.save(ledger)
}

// open reports whether Robot may still have news about the order.
func (l Record) open() bool {
	return l.State == orderSending || l.State == orderUnclear || (l.State == orderPlaced && l.Status != "ready" && l.Status != "cancelled")
}

// settle applies Robot's list to one order.
func (l *Record) settle(list []Transaction, known map[string]bool, now time.Time) {
	for _, t := range list {
		lost := l.Transaction == "" && !known[t.ID] && strings.Trim(string(t.Product.ID), `"`) == l.Product && t.Date.After(l.Time.Add(-5*time.Minute))
		if lost || (l.Transaction != "" && t.ID == l.Transaction) {
			known[t.ID] = true
			l.State, l.Transaction, l.Status, l.Server, l.IP = orderPlaced, t.ID, t.Status, t.Server, t.IP
			l.startKeepTime(now)
			return
		}
	}
	// Robot lists an accepted order at once; after a quarter of an hour it is safe to say it never arrived.
	if l.Transaction == "" && now.Sub(l.Time) > 15*time.Minute {
		l.State = orderNotFound
	}
}

// Find returns the remembered order with this transaction id.
func (o *Orders) Find(transaction string) (Record, error) {
	ledger, err := o.load()
	if err != nil {
		return Record{}, err
	}
	for _, l := range ledger {
		if l.Transaction == transaction && transaction != "" {
			return l, nil
		}
	}
	return Record{}, fmt.Errorf("order %q was not placed from this computer", transaction)
}

// MarkProvisioned remembers that setup has touched the server: from then on it
// may hold data and is only wiped after a typed confirmation.
func (o *Orders) MarkProvisioned(transaction string) error {
	unlock, err := o.lock()
	if err != nil {
		return err
	}
	defer unlock()
	ledger, err := o.load()
	if err != nil {
		return err
	}
	for i := range ledger {
		if ledger[i].Transaction == transaction {
			ledger[i].Provisioned = true
		}
	}
	return o.save(ledger)
}
