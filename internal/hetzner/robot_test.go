package hetzner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAItest user@pc"

// fakeRobot is the Robot web service with one server and one auction offer.
type fakeRobot struct {
	mu                    sync.Mutex
	calls                 []string
	price                 string
	keys                  string
	clock                 time.Duration // offset of Hetzner's clock
	onOrder               func(w http.ResponseWriter, r *http.Request)
	ordered               []string // JSON transactions
	servers               []string
	cancelled, failCancel bool
	fail401               bool
	hostKeys              string
	rescueOn              bool
	forms                 []string
	onReset               func()
}

func (f *fakeRobot) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeRobot) transaction(id, status string, at time.Time, server string) string {
	return fmt.Sprintf(`{"transaction":{"id":%q,"date":%q,"status":%q,"server_number":%s,"server_ip":null,"product":{"id":42,"name":"SB64"}}}`,
		id, at.Format(time.RFC3339), status, server)
}

func (f *fakeRobot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	w.Header().Set("Date", time.Now().Add(f.clock).UTC().Format(http.TimeFormat))
	if u, p, _ := r.BasicAuth(); f.fail401 || u != "ws" || p != "pw" {
		http.Error(w, `{"error":{"status":401,"code":"UNAUTHORIZED","message":"Unauthorized"}}`, http.StatusUnauthorized)
		return
	}
	_ = r.ParseForm()
	product := `{"product":{"id":42,"name":"Server Auction","description":["CPU","2x HDD 4,0 TB SATA Enterprise","2x SSD M.2 NVMe 512 GB"],"dist":["Rescue system"],"cpu":"Ryzen 5","memory_size":64,"hdd_size":512,"hdd_count":2,
		"datacenter":"FSN1-DC5","price_vat":"` + f.price + `","price_hourly_vat":"0.06","price_setup_vat":"0.0000",
		"orderable_addons":[{"id":"primary_ipv4","prices":[{"location":"FSN1","price":{"gross":"2.0200","hourly_gross":"0.0032"},"price_setup":{"gross":"0.0000"}}]}]}}`
	switch r.Method + " " + r.URL.Path {
	case "GET /order/server_market/product":
		fmt.Fprint(w, "["+product+"]")
	case "GET /order/server_market/product/42":
		fmt.Fprint(w, product)
	case "GET /order/server_market/transaction":
		fmt.Fprint(w, "["+strings.Join(f.ordered, ",")+"]")
	case "POST /order/server_market/transaction":
		f.forms = append(f.forms, r.PostForm.Encode())
		f.onOrder(w, r)
	case "GET /key":
		if f.keys == "" {
			http.Error(w, `{"error":{"status":404,"code":"NOT_FOUND","message":"No keys found"}}`, http.StatusNotFound)
			return
		}
		fmt.Fprint(w, f.keys)
	case "POST /key":
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"key":{"name":"proxkube","fingerprint":"aa:bb","data":""}}`)
	case "GET /server":
		fmt.Fprint(w, "["+strings.Join(f.servers, ",")+"]")
	case "GET /server/7/cancellation":
		fmt.Fprintf(w, `{"cancellation":{"server_ip":"192.0.2.7","cancelled":%v,"reservation_possible":true}}`, f.cancelled)
	case "POST /server/7/cancellation":
		if f.failCancel || r.PostForm.Get("cancellation_date") != "now" || r.PostForm.Get("reserve_location") != "false" {
			http.Error(w, `{"error":{"status":500,"code":"INTERNAL_ERROR","message":"no"}}`, http.StatusInternalServerError)
			return
		}
		f.cancelled = true
		fmt.Fprint(w, `{}`)
	case "GET /server/7":
		fmt.Fprint(w, `{"server":{"server_number":7,"server_name":"box","server_ip":"192.0.2.7","product":"SB64","dc":"FSN1","status":"ready","rescue":true,"reset":true}}`)
	case "GET /boot/7/rescue":
		fmt.Fprintf(w, `{"rescue":{"active":%v,"password":null}}`, f.rescueOn)
	case "DELETE /boot/7/rescue":
		f.rescueOn = false
		fmt.Fprint(w, `{}`)
	case "POST /boot/7/rescue":
		f.rescueOn = true
		fmt.Fprint(w, `{"rescue":{"active":true,"password":"geheim","host_key":[`+f.hostKeys+`]}}`)
	case "POST /reset/7":
		if f.onReset != nil {
			f.onReset()
		}
		fmt.Fprint(w, `{}`)
	default:
		http.Error(w, "unexpected "+r.URL.Path, http.StatusTeapot)
	}
}

func startRobot(t *testing.T) (*fakeRobot, *Orders) {
	t.Helper()
	f := &fakeRobot{price: "40.0000"}
	f.onOrder = func(w http.ResponseWriter, r *http.Request) {
		tr := f.transaction("B1", "in process", time.Now().Add(f.clock), "null")
		if r.PostForm.Get("test") != "true" {
			f.ordered = append(f.ordered, tr)
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, tr)
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "ws", "pw")
	if err != nil {
		t.Fatal(err)
	}
	return f, &Orders{Client: c, Path: filepath.Join(t.TempDir(), "orders.json")}
}

func goodOrder() OrderRequest {
	return OrderRequest{Market: true, Product: "42", Confirm: "#42", Hourly: 0.0632, Monthly: 42.02, PublicKey: testKey}
}

const orderCall = "POST /order/"

func TestOrderIsSentOnceWithIPv4AndRescue(t *testing.T) {
	f, o := startRobot(t)
	rec, err := o.Place(context.Background(), goodOrder())
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != orderPlaced || rec.Transaction != "B1" || rec.Monthly != 42.02 {
		t.Errorf("record = %+v", rec)
	}
	for _, want := range []string{"addon%5B%5D=primary_ipv4", "dist=Rescue+system", "product_id=42", "authorized_key%5B%5D=aa%3Abb"} {
		if !strings.Contains(f.forms[0], want) {
			t.Errorf("order form lacks %s: %s", want, f.forms[0])
		}
	}
	if strings.Contains(f.forms[0], "comment") || strings.Contains(f.forms[0], "test") {
		t.Errorf("unexpected field: %s", f.forms[0])
	}
	// The double click: same server, and any other one while this is being delivered.
	if _, err := o.Place(context.Background(), goodOrder()); err == nil {
		t.Error("the same server could be ordered twice")
	}
	if n := f.count(orderCall); n != 1 {
		t.Errorf("%d orders were sent, want 1", n)
	}
}

func TestOrderRefusals(t *testing.T) {
	for name, change := range map[string]func(*fakeRobot, *OrderRequest){
		"wrong name":     func(_ *fakeRobot, r *OrderRequest) { r.Confirm = "43" },
		"generic name":   func(_ *fakeRobot, r *OrderRequest) { r.Confirm = "Server Auction" },
		"hourly went up": func(_ *fakeRobot, r *OrderRequest) { r.Hourly = 0.06 },
		"no name":        func(_ *fakeRobot, r *OrderRequest) { r.Confirm = "" },
		"price went up":  func(f *fakeRobot, _ *OrderRequest) { f.price = "40.0100" },
		"price unknown":  func(f *fakeRobot, _ *OrderRequest) { f.price = "" },
		"price not seen": func(_ *fakeRobot, r *OrderRequest) { r.Monthly = 0 },
		"no such server": func(_ *fakeRobot, r *OrderRequest) { r.Product = "42/../43" },
	} {
		t.Run(name, func(t *testing.T) {
			f, o := startRobot(t)
			r := goodOrder()
			change(f, &r)
			if _, err := o.Place(context.Background(), r); err == nil {
				t.Error("order was accepted")
			}
			if n := f.count(orderCall); n != 0 {
				t.Errorf("%d orders were sent", n)
			}
		})
	}
}

func TestTestOrderLeavesNoTrace(t *testing.T) {
	f, o := startRobot(t)
	r := goodOrder()
	r.Test = true
	rec, err := o.Place(context.Background(), r)
	if err != nil || rec.State != "test" {
		t.Fatalf("%+v, %v", rec, err)
	}
	if !strings.Contains(f.forms[0], "test=true") {
		t.Errorf("test order without test=true: %s", f.forms[0])
	}
	if l, _ := o.load(); len(l) != 0 {
		t.Errorf("test order was stored: %+v", l)
	}
}

// The dangerous case: Hetzner accepts the order, but the answer never arrives.
// The clock of the PC being an hour off must not matter.
func TestLostAnswerBlocksUntilSettled(t *testing.T) {
	for _, clock := range []time.Duration{0, -time.Hour, time.Hour} {
		t.Run(clock.String(), func(t *testing.T) {
			f, o := startRobot(t)
			f.clock = clock
			f.onOrder = func(w http.ResponseWriter, _ *http.Request) {
				f.ordered = append(f.ordered, f.transaction("B9", "ready", time.Now().Add(f.clock), "7"))
				c, _, _ := w.(http.Hijacker).Hijack()
				_ = c.Close()
			}
			if _, err := o.Place(context.Background(), goodOrder()); !errors.Is(err, ErrUnclear) {
				t.Fatalf("err = %v", err)
			}
			if _, err := o.Place(context.Background(), goodOrder()); !errors.Is(err, ErrUnclear) {
				t.Fatalf("second order: err = %v", err)
			}
			if n := f.count(orderCall); n != 1 {
				t.Fatalf("%d orders were sent, want 1", n)
			}
			l, err := o.Refresh(context.Background())
			if err != nil || len(l) != 1 || l[0].State != orderPlaced || l[0].Transaction != "B9" || l[0].Server != 7 {
				t.Fatalf("ledger = %+v, %v", l, err)
			}
		})
	}
}

func TestOrderThatNeverArrived(t *testing.T) {
	f, o := startRobot(t)
	f.onOrder = func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusBadGateway) }
	if _, err := o.Place(context.Background(), goodOrder()); !errors.Is(err, ErrUnclear) {
		t.Fatalf("err = %v", err)
	}
	if l, _ := o.Refresh(context.Background()); l[0].State != orderUnclear {
		t.Errorf("settled too early: %+v", l[0])
	}
	f.clock = 20 * time.Minute
	if _, err := o.Refresh(context.Background()); err != nil { // learns Hetzner's clock
		t.Fatal(err)
	}
	if l, _ := o.Refresh(context.Background()); l[0].State != orderNotFound {
		t.Errorf("still blocked: %+v", l[0])
	}
}

func TestRejectedOrderDoesNotBlock(t *testing.T) {
	f, o := startRobot(t)
	f.onOrder = func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"status":412,"code":"PRECONDITION_FAILED","message":"x"}}`, http.StatusPreconditionFailed)
	}
	_, err := o.Place(context.Background(), goodOrder())
	if err == nil || errors.Is(err, ErrUnclear) || !strings.Contains(err.Error(), "enable ordering") {
		t.Fatalf("err = %v", err)
	}
	if l, _ := o.load(); mayOrder(l, goodOrder()) != nil {
		t.Error("a refused order blocks the next one")
	}
}

func TestRedirectDoesNotRepeatTheOrder(t *testing.T) {
	f, o := startRobot(t)
	f.onOrder = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusTemporaryRedirect)
	}
	if _, err := o.Place(context.Background(), goodOrder()); !errors.Is(err, ErrUnclear) {
		t.Fatalf("err = %v", err)
	}
	if n := f.count(orderCall); n != 1 {
		t.Errorf("%d orders were sent, want 1", n)
	}
}

func TestWrongLoginIsTriedOnce(t *testing.T) {
	f, o := startRobot(t)
	f.fail401 = true
	for range 3 {
		if _, err := o.Client.Servers(context.Background()); err == nil {
			t.Fatal("no error")
		}
	}
	if len(f.calls) != 1 {
		t.Errorf("%d login attempts, want 1", len(f.calls))
	}
}

// Without ordering enabled Hetzner answers 401 to a correct login, but only below /order.
func TestOrderingNotEnabledIsNotAWrongPassword(t *testing.T) {
	f, o := startRobot(t)
	f.fail401 = true
	if _, err := o.Client.Offers(context.Background(), true); err == nil || !strings.Contains(err.Error(), "enable ordering") {
		t.Errorf("offers: err = %v", err)
	}
	_, o = startRobot(t)
	o.Client.password = "wrong"
	if _, err := o.Client.Servers(context.Background()); err == nil || !strings.Contains(err.Error(), "rejected the login") {
		t.Errorf("servers: err = %v", err)
	}
}

func TestClientRefusesPlainHTTP(t *testing.T) {
	if _, err := NewClient("http://robot.example.net", "a", "b"); err == nil {
		t.Error("login would be sent unencrypted")
	}
	if _, err := NewClient("", "", ""); !errors.Is(err, ErrNoCredentials) {
		t.Errorf("err = %v", err)
	}
}

func TestAuctionOfferDetails(t *testing.T) {
	_, o := startRobot(t)
	l, err := o.Client.Offers(context.Background(), true)
	if err != nil || len(l) != 1 {
		t.Fatalf("%v, %v", l, err)
	}
	if l[0].Hourly != 0.0632 || l[0].Monthly != 42.02 || l[0].Confirm != "42" || !l[0].SSD ||
		l[0].Drives != "2x HDD 4,0 TB SATA Enterprise + 2x SSD M.2 NVMe 512 GB" {
		t.Errorf("offer = %+v", l[0])
	}
	for name, c := range map[string]struct {
		f    Filter
		want int
	}{
		"all": {Filter{}, 1}, "germany": {Filter{Country: "de", SSD: true, NoSetupFee: true, MaxHourly: 0.0632, MinRAM: 64}, 1},
		"finland": {Filter{Country: "FI"}, 0}, "hourly": {Filter{MaxHourly: 0.06}, 0}, "ram": {Filter{MinRAM: 128}, 0},
	} {
		if got := len(c.f.Apply(l)); got != c.want {
			t.Errorf("filter %s: %d offers", name, got)
		}
	}
	if _, ssd := drives([]string{"2x HDD 4,0 TB SATA Enterprise"}); ssd {
		t.Error("hard disks counted as SSD")
	}
}

func TestOffersOfNewServers(t *testing.T) {
	p := product{
		ID: []byte(`"AX42"`), Name: "AX42", Description: []string{"AMD Ryzen 7 PRO", "2 x 32 GB DDR5 ECC RAM"}, Dist: []string{"Rescue system"},
		Prices: []locationPrice{{Location: "FSN1", Price: price{Gross: "50.00"}, Setup: price{Gross: "39.00"}}, {Location: "HEL1", Price: price{Gross: "48.00"}, Setup: price{Gross: "39.00"}}},
		Addons: []addon{{ID: ipv4Addon, Prices: []locationPrice{{Location: "FSN1", Price: price{Gross: "2.00"}, Setup: price{Gross: "1.00"}}}}},
	}
	o := p.offers(false)
	if len(o) != 2 || o[0].ID != "AX42" || o[0].RAMGB != 64 || o[0].Monthly != 52 || o[0].Setup != 40 || o[0].Unsuitable != "" {
		t.Errorf("FSN1 = %+v", o[0])
	}
	if o[1].Unsuitable == "" {
		t.Error("offer without IPv4 is usable")
	}
	p.Description[0] = "Ampere Altra Q80-30"
	if p.offers(false)[0].Unsuitable == "" {
		t.Error("ARM server is usable")
	}
}
