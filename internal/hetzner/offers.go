package hetzner

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Offer is one server that can be ordered. All prices include VAT the way
// Robot reports it for this account.
type Offer struct {
	ID          string   `json:"id"`
	Market      bool     `json:"market"` // server auction (billed by the hour, no minimum term)
	Name        string   `json:"name"`
	CPU         string   `json:"cpu"`
	Benchmark   int      `json:"benchmark,omitempty"`
	RAMGB       int      `json:"ramGB"`
	DiskCount   int      `json:"diskCount,omitempty"`
	DiskGB      int      `json:"diskGB,omitempty"`
	Location    string   `json:"location"`
	Country     string   `json:"country"` // DE, FI or "" when unknown
	Description []string `json:"description"`
	// Monthly and Setup are the totals of server and IPv4 address.
	Monthly     float64 `json:"monthly"`
	Setup       float64 `json:"setup"`
	Hourly      float64 `json:"hourly"` // server and IPv4 address, 0 = not billed by the hour
	IPv4Monthly float64 `json:"ipv4Monthly"`
	Currency    string  `json:"currency"`
	Drives      string  `json:"drives"` // as Hetzner describes them
	SSD         bool    `json:"ssd"`
	// Confirm is what the user types to order: the name, or the offer number in
	// the auction, where every server is called "Server Auction".
	Confirm string `json:"confirm"`
	// Unsuitable says why proxkube cannot use this server ("" = fine).
	Unsuitable string `json:"unsuitable,omitempty"`
}

// MinRAMGB is the smallest server the setup accepts.
const MinRAMGB = 16

type price struct {
	Gross       string `json:"gross"`
	HourlyGross string `json:"hourly_gross"`
}

type locationPrice struct {
	Location string `json:"location"`
	Price    price  `json:"price"`
	Setup    price  `json:"price_setup"`
}

type addon struct {
	ID     string          `json:"id"`
	Prices []locationPrice `json:"prices"`
}

type product struct {
	ID          json.RawMessage `json:"id"` // string for new servers, number in the auction
	Name        string          `json:"name"`
	Description []string        `json:"description"`
	Dist        []string        `json:"dist"`
	Prices      []locationPrice `json:"prices"`
	Addons      []addon         `json:"orderable_addons"`

	CPU         string  `json:"cpu"`
	Benchmark   int     `json:"cpu_benchmark"`
	MemorySize  float64 `json:"memory_size"`
	HDDSize     float64 `json:"hdd_size"`
	HDDCount    int     `json:"hdd_count"`
	Datacenter  string  `json:"datacenter"`
	PriceVAT    string  `json:"price_vat"`
	HourlyVAT   string  `json:"price_hourly_vat"`
	PriceSetVAT string  `json:"price_setup_vat"`
}

const ipv4Addon = "primary_ipv4"

// Offers lists new servers (market=false) or the server auction (market=true),
// cheapest first.
func (c *Client) Offers(ctx context.Context, market bool) ([]Offer, error) {
	var raw []struct {
		Product product `json:"product"`
	}
	if err := c.call(ctx, http.MethodGet, productPath(market), nil, &raw); err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Offer
	for _, r := range raw {
		out = append(out, r.Product.offers(market)...)
	}
	currency := c.currency(ctx)
	for i := range out {
		out[i].Currency = currency
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Monthly < out[j].Monthly })
	return out, nil
}

// Offer fetches one product again (current price and availability).
func (c *Client) Offer(ctx context.Context, market bool, id, location string) (Offer, error) {
	if !safeID.MatchString(id) {
		return Offer{}, fmt.Errorf("invalid product id %q", id)
	}
	var raw struct {
		Product product `json:"product"`
	}
	if err := c.call(ctx, http.MethodGet, productPath(market)+"/"+id, nil, &raw); err != nil {
		if isNotFound(err) {
			return Offer{}, fmt.Errorf("server %s is no longer available", id)
		}
		return Offer{}, err
	}
	offers := raw.Product.offers(market)
	for _, o := range offers {
		if market || strings.EqualFold(o.Location, location) || (location == "" && len(offers) == 1) {
			o.Currency = c.currency(ctx)
			return o, nil
		}
	}
	return Offer{}, fmt.Errorf("server %s is not available in location %q", id, location)
}

// currency is the currency of the account's prices ("" if Robot does not say).
func (c *Client) currency(ctx context.Context) string {
	var raw struct {
		Currency string `json:"currency"`
	}
	_ = c.call(ctx, http.MethodGet, "/order/currency", nil, &raw)
	return raw.Currency
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func productPath(market bool) string {
	if market {
		return "/order/server_market/product"
	}
	return "/order/server/product"
}

func (p product) offers(market bool) []Offer {
	base := Offer{
		ID: strings.Trim(string(p.ID), `"`), Market: market, Name: p.Name, Description: p.Description,
		CPU: p.CPU, Benchmark: p.Benchmark, RAMGB: int(p.MemorySize), DiskCount: p.HDDCount, DiskGB: int(p.HDDSize),
	}
	if base.CPU == "" && len(p.Description) > 0 {
		base.CPU = p.Description[0]
	}
	if base.RAMGB == 0 {
		base.RAMGB = ramFromText(p.Description)
	}
	base.Drives, base.SSD = drives(p.Description)
	if base.Drives == "" && base.DiskCount > 0 {
		base.Drives = fmt.Sprintf("%d x %d GB", base.DiskCount, base.DiskGB)
	}
	base.Confirm = base.Name
	if market {
		base.Confirm = base.ID
	}
	prices := p.Prices
	if market {
		prices = []locationPrice{{
			Location: p.Datacenter,
			Price:    price{Gross: p.PriceVAT, HourlyGross: p.HourlyVAT}, Setup: price{Gross: p.PriceSetVAT},
		}}
	}
	out := make([]Offer, 0, len(prices))
	for _, lp := range prices {
		o := base
		o.Location, o.Country = lp.Location, country(lp.Location)
		o.Unsuitable = p.unsuitable(o.RAMGB)
		if err := o.addPrices(lp, p.Addons); err != nil && o.Unsuitable == "" {
			o.Unsuitable = err.Error()
		}
		out = append(out, o)
	}
	return out
}

// country maps a Hetzner location ("FSN1", "HEL1-DC2") to its country.
func country(location string) string {
	switch l := strings.ToUpper(location); {
	case strings.HasPrefix(l, "FSN"), strings.HasPrefix(l, "NBG"):
		return "DE"
	case strings.HasPrefix(l, "HEL"):
		return "FI"
	}
	return ""
}

// Filter selects offers; zero values do not restrict anything.
type Filter struct {
	MinRAM, MaxPrice, MaxHourly float64
	SSD, NoSetupFee             bool
	Country                     string
	Limit                       int
}

// Apply returns the usable offers that match, in their order.
func (f Filter) Apply(list []Offer) []Offer {
	out := []Offer{}
	for _, o := range list {
		if f.Limit > 0 && len(out) == f.Limit {
			break
		}
		if o.Unsuitable == "" && f.priceFits(o) && float64(o.RAMGB) >= f.MinRAM && (!f.SSD || o.SSD) &&
			(f.Country == "" || strings.EqualFold(f.Country, o.Country)) {
			out = append(out, o)
		}
	}
	return out
}

func (f Filter) priceFits(o Offer) bool {
	return (f.MaxPrice == 0 || o.Monthly <= f.MaxPrice) && (!f.NoSetupFee || o.Setup == 0) &&
		(f.MaxHourly == 0 || (o.Hourly > 0 && o.Hourly <= f.MaxHourly))
}

// addPrices fills the totals. A price that cannot be read makes the offer
// unusable: nobody may order something whose cost is unknown.
func (o *Offer) addPrices(lp locationPrice, addons []addon) error {
	ip, ok := ipv4Price(addons, lp.Location)
	if !ok {
		return fmt.Errorf("no IPv4 address available")
	}
	var bad error
	num := func(s string) float64 {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			bad = fmt.Errorf("price unknown")
			return 0
		}
		return v
	}
	o.IPv4Monthly = cents(num(ip.Price.Gross))
	o.Monthly = cents(num(lp.Price.Gross) + num(ip.Price.Gross))
	o.Setup = cents(num(lp.Setup.Gross) + num(ip.Setup.Gross))
	h, err := strconv.ParseFloat(lp.Price.HourlyGross, 64)
	hip, errIP := strconv.ParseFloat(ip.Price.HourlyGross, 64)
	if err == nil && errIP == nil {
		o.Hourly = math.Round((h+hip)*1e4) / 1e4
	}
	if bad == nil && o.Monthly <= 0 {
		bad = fmt.Errorf("price unknown")
	}
	return bad
}

func cents(v float64) float64 { return math.Round(v*100) / 100 }

// ipv4Price finds the IPv4 price for a location ("FSN1" or "FSN1-DC5").
func ipv4Price(addons []addon, location string) (locationPrice, bool) {
	for _, a := range addons {
		if a.ID != ipv4Addon {
			continue
		}
		for _, p := range a.Prices {
			if strings.HasPrefix(strings.ToUpper(location), strings.ToUpper(p.Location)) {
				return p, true
			}
		}
	}
	return locationPrice{}, false
}

func (p product) unsuitable(ramGB int) string {
	text := strings.ToLower(p.Name + " " + p.CPU + " " + strings.Join(p.Description, " "))
	for _, arm := range []string{"ampere", "altra", "arm64", "neoverse"} {
		if strings.Contains(text, arm) {
			return "ARM processor – Proxmox VE needs x86"
		}
	}
	if ramGB < MinRAMGB {
		return fmt.Sprintf("less than %d GB RAM", MinRAMGB)
	}
	if p.rescueDist() == "" {
		return "cannot be delivered with the rescue system"
	}
	return ""
}

func (p product) rescueDist() string {
	for _, d := range p.Dist {
		if strings.Contains(strings.ToLower(d), "rescue") {
			return d
		}
	}
	return ""
}

var (
	driveText = regexp.MustCompile(`(?i)\b(HDD|SSD|NVMe)\b`)
	ssdText   = regexp.MustCompile(`(?i)\b(SSD|NVMe)\b`)
)

// drives returns the description lines about disks and whether one is an SSD.
func drives(description []string) (text string, ssd bool) {
	var out []string
	for _, l := range description {
		if driveText.MatchString(l) {
			out = append(out, strings.TrimSpace(l))
			ssd = ssd || ssdText.MatchString(l)
		}
	}
	return strings.Join(out, " + "), ssd
}

var ramText = regexp.MustCompile(`(?i)(?:(\d+)\s*x\s*)?(\d+)\s*GB\s+(?:ECC\s+)?(?:reg\.?\s+)?(?:ECC\s+)?(?:DDR|RAM)`)

func ramFromText(lines []string) int {
	for _, l := range lines {
		m := ramText.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		if f, err := strconv.Atoi(m[1]); err == nil && f > 0 {
			n *= f
		}
		return n
	}
	return 0
}
