package hetzner

import (
	"context"
	"fmt"
	"math"
	"time"
)

// Cost is what one server has cost so far. It is an estimate: Robot has no
// invoice interface, so it is calculated from the agreed prices and the time
// since the order. Hetzner bills by the hour, up to the monthly price.
type Cost struct {
	Server    int        `json:"server"`
	Name      string     `json:"name"`
	IP        string     `json:"ip"`
	Location  string     `json:"location"`
	Country   string     `json:"country"`
	Currency  string     `json:"currency"`
	Known     bool       `json:"known"` // false: not ordered through proxkube, price unknown
	Cancelled bool       `json:"cancelled"`
	Order     string     `json:"order"`
	KeepHours float64    `json:"keepHours,omitempty"` // cancellation planned
	CancelAt  *time.Time `json:"cancelAt,omitempty"`
	CancelErr string     `json:"cancelError,omitempty"`
	Start     time.Time  `json:"start"`
	End       *time.Time `json:"end,omitempty"` // no longer in the account
	Hourly    float64    `json:"hourly"`
	Monthly   float64    `json:"monthly"`
	Setup     float64    `json:"setup"`
	Month     float64    `json:"month"` // this calendar month, without setup
	Total     float64    `json:"total"` // everything since the order, with setup
}

// usage prices the time from start to end: by the hour, capped per calendar month.
func usage(start, end time.Time, hourly, monthly float64) (total, lastMonth float64) {
	for from := start.UTC(); from.Before(end); {
		next := time.Date(from.Year(), from.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		to := next
		if end.Before(next) {
			to = end
		}
		lastMonth = monthly
		if hourly > 0 {
			lastMonth = math.Min(monthly, to.Sub(from).Hours()*hourly)
		}
		total += lastMonth
		from = next
	}
	return total, lastMonth
}

// Costs lists the running costs of all servers of the account, and those of
// ordered servers that are gone again.
func (o *Orders) Costs(ctx context.Context) ([]Cost, error) {
	servers, err := o.Client.Servers(ctx)
	if err != nil {
		return nil, err
	}
	ledger, err := o.Refresh(ctx)
	if err != nil {
		return nil, err
	}
	now := o.Client.Now()
	byNumber := map[int]Server{}
	for _, s := range servers {
		byNumber[s.Number] = s
	}
	out, changed := []Cost{}, false
	for i := range ledger {
		l := &ledger[i]
		if l.State != orderPlaced || l.Server == 0 {
			continue
		}
		s, there := byNumber[l.Server]
		if !there && l.Ended == nil {
			l.Ended, changed = &now, true
		}
		delete(byNumber, l.Server)
		out = append(out, l.cost(s, now))
	}
	for _, s := range servers {
		if _, unknown := byNumber[s.Number]; unknown {
			out = append(out, Cost{Server: s.Number, Name: s.Product, IP: s.IP, Location: s.DC, Country: country(s.DC), Cancelled: s.Cancelled})
		}
	}
	if changed {
		return out, o.storeEnded(ledger)
	}
	return out, nil
}

func (l Record) cost(s Server, now time.Time) Cost {
	c := Cost{
		Server: l.Server, Name: l.Name, IP: l.IP, Location: l.Location, Country: country(l.Location), Currency: l.Currency, Known: true,
		Cancelled: s.Cancelled, Start: l.Time, End: l.Ended, Hourly: l.Hourly, Monthly: l.Monthly, Setup: l.Setup,
	}
	c.Order, c.CancelErr = l.Transaction, l.CancelError
	c.Cancelled = c.Cancelled || l.CancelDone
	if l.Planned() {
		c.KeepHours, c.CancelAt = l.KeepHours, l.CancelAt
	}
	if l.Market {
		c.Name = fmt.Sprintf("%s #%s", l.Name, l.Product)
	}
	end := now
	if l.Ended != nil {
		end = *l.Ended
	}
	c.Total, c.Month = usage(l.Time, end, l.Hourly, l.Monthly)
	c.Total += l.Setup
	if end.Year() != now.Year() || end.Month() != now.Month() {
		c.Month = 0
	}
	return c
}

// storeEnded saves which servers are gone.
func (o *Orders) storeEnded(seen []Record) error {
	unlock, err := o.lock()
	if err != nil {
		return err
	}
	defer unlock()
	ledger, err := o.load()
	if err != nil {
		return err
	}
	ended := map[string]*time.Time{}
	for _, l := range seen {
		ended[l.Transaction] = l.Ended
	}
	for i := range ledger {
		if ledger[i].Ended == nil {
			ledger[i].Ended = ended[ledger[i].Transaction]
		}
	}
	return o.save(ledger)
}
