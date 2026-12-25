package hetzner

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// GroupTotal is what several offers cost together.
type GroupTotal struct {
	Offers                 []Offer
	Monthly, Hourly, Setup float64
	Currency               string
	// Confirm is what the user has to type: the total monthly price.
	Confirm string
}

// Total adds up the offers and checks that they can form one cluster.
func (o *Orders) Total(ctx context.Context, market bool, products []string, location string) (GroupTotal, error) {
	var t GroupTotal
	if n := len(products); n < MinGroup || n > MaxGroup {
		return t, fmt.Errorf("a highly available cluster needs %d to %d servers, not %d", MinGroup, MaxGroup, n)
	}
	seen := map[string]bool{}
	for _, p := range products {
		if market && seen[p] {
			return t, fmt.Errorf("auction server %s is listed twice", p)
		}
		seen[p] = true
		cur, err := o.Client.Offer(ctx, market, p, location)
		if err != nil {
			return t, fmt.Errorf("%s: %w", p, err)
		}
		if cur.Unsuitable != "" {
			return t, fmt.Errorf("%s cannot be used: %s", cur.Confirm, cur.Unsuitable)
		}
		if len(t.Offers) > 0 && Site(cur.Location) != Site(t.Offers[0].Location) {
			return t, fmt.Errorf("the servers are at different locations (%s and %s) – a cluster needs short ways, choose one location", t.Offers[0].Location, cur.Location)
		}
		t.Offers = append(t.Offers, cur)
		t.Monthly, t.Hourly, t.Setup, t.Currency = cents(t.Monthly+cur.Monthly), t.Hourly+cur.Hourly, cents(t.Setup+cur.Setup), cur.Currency
	}
	t.Confirm = fmt.Sprintf("%.2f", t.Monthly)
	return t, nil
}

// PlaceGroup orders several servers with one confirmation. r carries the totals
// the user has agreed to; r.Product is ignored. Every order is first sent as a
// test, so that nothing is bought if Hetzner refuses one of them. If a server
// is sold in between, the ones already bought are returned with the error;
// nothing is ever ordered again on its own.
func (o *Orders) PlaceGroup(ctx context.Context, r OrderRequest, products []string) ([]Record, error) {
	t, err := o.Total(ctx, r.Market, products, r.Location)
	if err != nil {
		return nil, err
	}
	if strings.ReplaceAll(strings.TrimSpace(r.Confirm), ",", ".") != t.Confirm {
		return nil, fmt.Errorf("confirmation does not match: type the total price per month, %q", t.Confirm)
	}
	if t.Monthly > r.Monthly+0.004 || t.Setup > r.Setup+0.004 || r.Hourly > 0 && t.Hourly > r.Hourly+0.0002 {
		return nil, fmt.Errorf("the price has changed: %.2f per month and %.2f setup together (you agreed to %.2f and %.2f) – nothing was ordered", t.Monthly, t.Setup, r.Monthly, r.Setup)
	}
	if !r.Test {
		if err := o.mayOrderAll(r, products); err != nil {
			return nil, err
		}
	}
	list, err := o.placeAll(ctx, r, t.Offers, true)
	if err != nil {
		return nil, fmt.Errorf("nothing was ordered: %w", err)
	}
	if r.Test {
		return list, nil
	}
	list, err = o.placeAll(ctx, r, t.Offers, false)
	switch {
	case errors.Is(err, ErrUnclear):
		return list, fmt.Errorf("%d of %d servers ordered, then: %w", len(list), len(t.Offers), err)
	case err != nil:
		return list, fmt.Errorf("%d of %d servers ordered, then: %w – the ordered ones cost money; choose a replacement or cancel them", len(list), len(t.Offers), err)
	}
	return list, nil
}

func (o *Orders) mayOrderAll(r OrderRequest, products []string) error {
	ledger, err := o.load()
	if err != nil {
		return err
	}
	for _, p := range products {
		r.Product = p
		if err := mayOrder(ledger, r); err != nil {
			return err
		}
	}
	return nil
}

// placeAll orders one after the other and stops at the first error.
func (o *Orders) placeAll(ctx context.Context, r OrderRequest, offers []Offer, test bool) ([]Record, error) {
	var done []Record
	for _, cur := range offers {
		r.Product, r.Confirm, r.Monthly, r.Setup, r.Hourly = cur.ID, cur.Confirm, cur.Monthly, cur.Setup, cur.Hourly
		r.Test, r.Another = test, true
		rec, err := o.Place(ctx, r)
		if err != nil {
			return done, fmt.Errorf("%s: %w", cur.Confirm, err)
		}
		done = append(done, rec)
	}
	return done, nil
}
