package hetzner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// shop sells the auction servers 41–43 and keeps count of real and test orders.
type shop struct {
	sold, refuseTest string
	broken           string // no answer for this one
	dc               string // of server 43
	real, test       []string
}

func (s *shop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id := path.Base(r.URL.Path)
	switch {
	case r.URL.Path == "/key" && r.Method == http.MethodGet:
		fmt.Fprint(w, "[]")
	case r.URL.Path == "/key":
		fmt.Fprint(w, `{"key":{"fingerprint":"aa:bb"}}`)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/order/server_market/product/"):
		dc := "FSN1-DC5"
		if id == "43" && s.dc != "" {
			dc = s.dc
		}
		fmt.Fprintf(w, `{"product":{"id":%s,"name":"Server Auction","dist":["Rescue system"],"cpu":"x","memory_size":64,"hdd_size":512,"hdd_count":2,"datacenter":%q,
			"price_vat":"40.00","price_hourly_vat":"0.06","price_setup_vat":"0.0000","orderable_addons":[{"id":"primary_ipv4","prices":[{"location":"FSN1","price":{"gross":"2.02","hourly_gross":"0.0032"},"price_setup":{"gross":"0"}},{"location":"HEL1","price":{"gross":"2.02","hourly_gross":"0.0032"},"price_setup":{"gross":"0"}}]}]}}`, id, dc)
	case r.Method == http.MethodPost:
		p := r.PostForm.Get("product_id")
		isTest := r.PostForm.Get("test") == "true"
		if isTest {
			s.test = append(s.test, p)
		} else {
			s.real = append(s.real, p)
		}
		switch {
		case isTest && p == s.refuseTest, !isTest && p == s.sold:
			http.Error(w, `{"error":{"status":404,"code":"NOT_FOUND","message":"sold"}}`, http.StatusNotFound)
		case !isTest && p == s.broken:
			http.Error(w, "bad gateway", http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"transaction":{"id":"B%s","status":"in process","server_number":null}}`, p)
		}
	default:
		http.Error(w, "unexpected", http.StatusTeapot)
	}
}

func openShop(t *testing.T, s *shop) *Orders {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "ws", "pw")
	if err != nil {
		t.Fatal(err)
	}
	return &Orders{Client: c, Path: filepath.Join(t.TempDir(), "orders.json")}
}

func groupOrder() OrderRequest {
	return OrderRequest{Market: true, Confirm: "126,06", Monthly: 126.06, Hourly: 0.1896, KeepHours: 4, PublicKey: testKey}
}

var three = []string{"41", "42", "43"}

func TestGroupOrder(t *testing.T) {
	s := &shop{}
	o := openShop(t, s)
	list, err := o.PlaceGroup(context.Background(), groupOrder(), three)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[2].Transaction != "B43" || list[1].KeepHours != 4 {
		t.Errorf("records = %+v", list)
	}
	if fmt.Sprint(s.test, s.real) != "[41 42 43] [41 42 43]" {
		t.Errorf("test orders %v, real orders %v", s.test, s.real)
	}
	// a second click buys nothing
	if _, err := o.PlaceGroup(context.Background(), groupOrder(), three); err == nil || len(s.real) != 3 {
		t.Errorf("ordered twice: %v, %v", err, s.real)
	}
}

func TestGroupOrderBuysNothingWhenSomethingIsWrong(t *testing.T) {
	for name, c := range map[string]struct {
		s        shop
		change   func(*OrderRequest)
		products []string
	}{
		"one refused in the test": {s: shop{refuseTest: "43"}},
		"other location":          {s: shop{dc: "HEL1-DC2"}},
		"wrong total":             {change: func(r *OrderRequest) { r.Confirm = "42.02" }},
		"nothing typed":           {change: func(r *OrderRequest) { r.Confirm = "" }},
		"agreed to less":          {change: func(r *OrderRequest) { r.Monthly = 120 }},
		"test only":               {change: func(r *OrderRequest) { r.Test = true }},
		"listed twice":            {products: []string{"41", "42", "41"}},
		"only two":                {products: []string{"41", "42"}},
	} {
		s, r := c.s, groupOrder()
		if c.change != nil {
			c.change(&r)
		}
		if c.products == nil {
			c.products = three
		}
		_, err := openShop(t, &s).PlaceGroup(context.Background(), r, c.products)
		if len(s.real) != 0 || (err == nil) != r.Test {
			t.Errorf("%s: err = %v, real orders = %v", name, err, s.real)
		}
	}
}

// Sold in the last second: what was bought is reported, nothing is retried.
func TestGroupOrderStopsHalfway(t *testing.T) {
	for _, s := range []*shop{{sold: "42"}, {broken: "42"}} {
		o := openShop(t, s)
		list, err := o.PlaceGroup(context.Background(), groupOrder(), three)
		if err == nil || !strings.Contains(err.Error(), "1 of 3") || len(list) != 1 || fmt.Sprint(s.real) != "[41 42]" {
			t.Errorf("err = %v, list = %+v, orders = %v", err, list, s.real)
		}
		if s.broken != "" && !errors.Is(err, ErrUnclear) {
			t.Errorf("an unclear order must block the next one: %v", err)
		}
	}
}
