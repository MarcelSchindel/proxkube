package hetzner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Hetzner only offers immediate cancellation of dedicated servers. A planned
// one is therefore kept in the ledger on this computer, and `proxkube hetzner
// cancel-due`, run regularly by the system's scheduler, carries it out.

// MaxKeepHours is the longest plan (one year).
const MaxKeepHours = 366 * 24

type cancellation struct {
	IP                  string `json:"server_ip"`
	Cancelled           bool   `json:"cancelled"`
	ReservationPossible bool   `json:"reservation_possible"`
}

func (c *Client) cancellation(ctx context.Context, number int) (cancellation, error) {
	var raw struct {
		Cancellation cancellation `json:"cancellation"`
	}
	err := c.call(ctx, http.MethodGet, fmt.Sprintf("/server/%d/cancellation", number), nil, &raw)
	return raw.Cancellation, err
}

// CancelNow cancels the server immediately; its data is lost. ip must be the
// address of that server. A server that is already cancelled or gone is fine.
func (c *Client) CancelNow(ctx context.Context, number int, ip string) error {
	cur, err := c.cancellation(ctx, number)
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if ip == "" || strings.TrimSpace(ip) != cur.IP {
		return fmt.Errorf("server %d has the address %s, not %q – not cancelled", number, cur.IP, ip)
	}
	if cur.Cancelled {
		return nil
	}
	form := url.Values{"cancellation_date": {"now"}}
	if cur.ReservationPossible {
		form.Set("reserve_location", "false")
	}
	return c.call(ctx, http.MethodPost, "/server/"+strconv.Itoa(number)+"/cancellation", form, nil)
}

// startKeepTime fixes the cancellation time once the server has been delivered.
func (l *Record) startKeepTime(now time.Time) {
	if l.KeepHours > 0 && l.CancelAt == nil && l.State == orderPlaced && l.Status == "ready" && l.Server > 0 {
		at := now.Add(time.Duration(l.KeepHours * float64(time.Hour))).Truncate(time.Second)
		l.CancelAt = &at
	}
}

// Planned reports whether a cancellation is still outstanding.
func (l Record) Planned() bool {
	return l.KeepHours > 0 && !l.CancelDone && l.Ended == nil && l.State != orderRejected && l.State != orderNotFound && l.Status != "cancelled"
}

var errNotOurs = errors.New("this server was not ordered from this computer – cancel it in Robot")

// change applies f to the order of a server under the lock.
func (o *Orders) change(match func(Record) bool, f func(*Record) error) error {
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
		if match(ledger[i]) {
			if err := f(&ledger[i]); err != nil {
				return err
			}
			return o.save(ledger)
		}
	}
	return errNotOurs
}

// Plan sets when a server is to be cancelled: hours from now, 0 withdraws the
// plan. Before the delivery the hours count from the delivery.
func (o *Orders) Plan(ctx context.Context, order string, hours float64) error {
	if hours < 0 || hours > MaxKeepHours {
		return fmt.Errorf("the time must be between 0 and %d hours", MaxKeepHours)
	}
	if _, err := o.Client.Servers(ctx); err != nil { // Hetzner's time: with a wrong PC clock the server would go too early
		return err
	}
	return o.change(func(l Record) bool { return order != "" && l.Transaction == order }, func(l *Record) error {
		if l.CancelDone || l.Ended != nil {
			return errors.New("this server is already cancelled")
		}
		l.KeepHours, l.CancelAt, l.CancelError = hours, nil, ""
		l.startKeepTime(o.Client.Now())
		return nil
	})
}

// CancelNow cancels a server immediately and notes that in its order, so that a
// planned cancellation does not run again. See Client.CancelNow about ip.
func (o *Orders) CancelNow(ctx context.Context, number int, ip string) error {
	if err := o.Client.CancelNow(ctx, number, ip); err != nil {
		return err
	}
	err := o.change(func(l Record) bool { return l.Server == number && l.Ended == nil }, func(l *Record) error {
		l.CancelDone, l.CancelError = true, ""
		return nil
	})
	if errors.Is(err, errNotOurs) {
		return nil // ordered in Robot
	}
	if err != nil {
		return fmt.Errorf("server %d is cancelled, but that could not be noted: %w", number, err)
	}
	return nil
}

// CancelDue cancels every server whose time has come and returns the orders it
// touched. Whatever fails stays planned and is tried again on the next run.
func (o *Orders) CancelDue(ctx context.Context) (done []Record, open int, err error) {
	ledger, err := o.load()
	if err != nil {
		return nil, 0, err
	}
	for _, l := range ledger {
		if l.Planned() {
			open++
		}
	}
	if open == 0 {
		return nil, 0, nil
	}
	if ledger, err = o.Refresh(ctx); err != nil { // delivered meanwhile?
		return nil, open, err
	}
	if _, err := o.Client.Servers(ctx); err != nil { // also tells Hetzner's time; the PC's clock may be wrong
		return nil, open, err
	}
	var failed error
	for _, l := range ledger {
		if !l.Planned() || l.CancelAt == nil || o.Client.Now().Before(*l.CancelAt) {
			continue
		}
		cancelErr := o.Client.CancelNow(ctx, l.Server, l.IP)
		id := l.Transaction
		if err := o.change(func(r Record) bool { return r.Transaction == id }, func(r *Record) error {
			r.CancelDone, r.CancelError = cancelErr == nil, ""
			if cancelErr != nil {
				r.CancelError = cancelErr.Error()
			}
			l = *r
			return nil
		}); err != nil {
			return done, open, err
		}
		if cancelErr != nil {
			failed = fmt.Errorf("cancel server %d: %w", l.Server, cancelErr)
			continue
		}
		open--
		done = append(done, l)
	}
	return done, open, failed
}
