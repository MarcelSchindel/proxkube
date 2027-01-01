package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/hetzner"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_hetzner.go – rented servers. Nothing here orders anything by itself: an
// order leaves the interface and asks in the terminal, with the price and a
// confirmation to type.

func hetznerClient(cfg runtimeConfig) (*hetzner.Orders, error) {
	get := func(k string) string { return firstNonEmpty(os.Getenv(k), cfg.EnvString(k)) }
	c, err := hetzner.NewClient(os.Getenv("HETZNER_ROBOT_URL"), get("HETZNER_ROBOT_USER"), get("HETZNER_ROBOT_PASSWORD"))
	if err != nil {
		return nil, err
	}
	return &hetzner.Orders{Client: c, Path: hetzner.DefaultLedgerPath()}, nil
}

var hetznerLoginForm = form("Connect with Hetzner", "Robot, for dedicated servers", "Create this login in Robot under Settings → Web service and app settings. It is not your normal one. It is stored in the configuration, which only you can read.", "Save",
	[]field{{label: "User", need: true}, {label: "Password", need: true, hide: true}}, func(v []string) tea.Cmd {
		return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
			return job(jobSpec{title: "Connect with Hetzner", reload: true, fn: func(say func(string)) error {
				c, err := hetzner.NewClient(os.Getenv("HETZNER_ROBOT_URL"), v[0], v[1])
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				list, err := c.Servers(ctx)
				if err != nil {
					return err
				}
				if err := core.SetConfigValues(path, map[string]string{"HETZNER_ROBOT_USER": v[0], "HETZNER_ROBOT_PASSWORD": v[1]}); err != nil {
					return err
				}
				say("✓ Connected, " + plural(len(list), "server") + " in this account")
				return nil
			}})(cfg, path)
		})
	})

func hetznerActions() []rowAction {
	return []rowAction{{key: "l", label: "login", do: func() tea.Cmd { return open("hetzner-login", hetznerLoginForm) }},
		{key: "o", label: "offers", do: func() tea.Cmd { return open("hetzner-offers", offersForm) }}}
}

func notConnected() browserData {
	return browserData{empty: "Not connected yet. Press l to enter the login of the Robot web service.", actions: hetznerActions()[:1]}
}

var openHetzner = browse("Rented servers", "Asking Hetzner …", func(cfg runtimeConfig, _ string) (browserData, error) {
	o, err := hetznerClient(cfg)
	if errors.Is(err, hetzner.ErrNoCredentials) {
		return notConnected(), nil
	}
	if err != nil {
		return browserData{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	list, err := o.Costs(ctx)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{empty: "No servers, no costs.", actions: hetznerActions(), notice: "Estimated from the agreed prices and the time since the order, including VAT. The invoice of Hetzner is what counts.",
		columns: []ui.Column{{Title: "Server"}, {Title: "State"}, {Title: "Address"}, {Title: "Hour", Right: true, Drop: 2}, {Title: "This month", Right: true}, {Title: "Total", Right: true, Drop: 1}, {Title: "Where", Drop: 3}}}
	month, cur := 0.0, ""
	for _, c := range list {
		name := strconv.Itoa(c.Server)
		state := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "runs")
		switch {
		case c.End != nil:
			state = ui.Dot(ui.Off) + " " + ui.C(ui.Dim, "ended")
		case c.Cancelled:
			state = ui.Dot(ui.Off) + " " + ui.C(ui.Dim, "cancelled")
		case c.CancelAt != nil:
			state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "ends "+c.CancelAt.Local().Format("2006-01-02 15:04"))
		}
		row := browserRow{cells: []string{ui.Raw(ui.White, name), state, c.IP, "?", "?", "?", c.Location}, detail: ui.C(ui.Dim, c.Name)}
		if c.Known {
			month, cur = month+c.Month, c.Currency
			row.cells[3], row.cells[4], row.cells[5] = fmt.Sprintf("%.4f", c.Hourly), fmt.Sprintf("%.2f %s", c.Month, c.Currency), fmt.Sprintf("%.2f %s", c.Total, c.Currency)
		}
		if c.CancelErr != "" {
			row.detail = ui.C(ui.Red, "The planned cancellation did not work yet: "+c.CancelErr)
		}
		if c.End == nil && !c.Cancelled {
			row.actions = serverActions(c)
		}
		d.rows = append(d.rows, row)
	}
	if month > 0 {
		d.sub = fmt.Sprintf("%.2f %s this month", month, cur)
	}
	return d, nil
})

func serverActions(c hetzner.Cost) []rowAction {
	n := strconv.Itoa(c.Server)
	out := []rowAction{
		{label: "Show the hardware", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Server " + n, args: []string{"hetzner", "details", "--server", n}})
		}},
		{label: "Make a cluster of it", note: "deletes what is on it", danger: true, do: func() tea.Cmd { return open("hetzner-setup", setupForm(n, c.IP)) }},
	}
	if c.Order != "" {
		out = append(out, rowAction{label: "Cancel it later", note: "after some hours", do: func() tea.Cmd { return open("cancel", cancelForm(c)) }})
		if c.KeepHours > 0 {
			out = append(out, rowAction{label: "Do not cancel it", note: "it goes on costing money", do: func() tea.Cmd {
				return openJob(jobSpec{title: "Keep server " + n, args: []string{"hetzner", "cancel", "--order", c.Order, "--keep"}, ask: "The planned cancellation is withdrawn. The server keeps running and costing money."})
			}})
		}
	}
	return append(out, rowAction{label: "Cancel it now", danger: true, do: func() tea.Cmd {
		return openJob(jobSpec{title: "Cancel server " + n + " now", args: []string{"hetzner", "cancel", "--server", n, "--now", "--confirm", c.IP}, danger: true, word: c.IP,
			ask: c.Name + "\n\nHetzner switches the server off right after this. ALL DATA on it is lost, also the apps and the backups on it. This cannot be undone. If it is part of a cluster, the cluster loses it."})
	}})
}

func cancelForm(c hetzner.Cost) openFunc {
	return form("Cancel later", "Server "+strconv.Itoa(c.Server), "Hetzner only knows “now”, so a schedule on this computer carries it out. Add this to your crontab, otherwise nothing happens:\n*/10 * * * * proxkube hetzner cancel-due\n\nALL DATA on the server is lost then.", "Plan it",
		[]field{{label: "In how many hours", value: "4", need: true, check: whole}, {label: "Address of the server", note: "to confirm", need: true, check: func(s string) string {
			if s != c.IP {
				return "This is not the address of the server: " + c.IP
			}
			return ""
		}}}, func(v []string) tea.Cmd {
			return openJob(jobSpec{title: "Plan the cancellation", args: []string{"hetzner", "cancel", "--order", c.Order, "--after", v[0]}})
		})
}

var openHetznerSetup = setupForm("", "")

func setupForm(number, ip string) openFunc {
	ips := func(s string) string {
		for _, x := range splitList(s) {
			if net.ParseIP(x) == nil {
				return x + " is not an IP address"
			}
		}
		return ""
	}
	numbers := func(s string) string {
		for _, x := range splitList(s) {
			if _, err := strconv.Atoi(x); err != nil {
				return x + " is not a server number"
			}
		}
		return ""
	}
	return form("Rented servers become a cluster", "One server, or 3 to 8 at one place", "proxkube installs Debian and Proxmox and then Kubernetes. EVERYTHING on the servers is deleted. Enter their addresses too: this protects you from choosing a wrong one. It takes about an hour.", "Set up",
		[]field{{label: "Server numbers", note: "from Robot, separated by spaces", value: number, need: true, check: numbers}, {label: "Their addresses", note: "in the same order", value: "", need: true, check: ips},
			{label: "Name of the cluster", value: "homelab", need: true, check: nodeName},
			{label: "Secure it", note: "the production template", value: "yes", options: []string{"yes", "no"}},
			{label: "Cloudflare token", note: "for your own domain, may stay empty", hide: true, check: notFlag},
			{label: "Domain for the apps", note: "such as k8s.example.net", check: notFlag}}, setupRented)
}

// setupRented starts everything with what was entered: number, address, name,
// whether it is secured, token and domain.
func setupRented(v []string) tea.Cmd {
	n, a := splitList(v[0]), splitList(v[1])
	if len(n) != len(a) {
		return func() tea.Msg { return toastMsg{text: "Please enter one address for each server", bad: true} }
	}
	flag := "--server"
	if len(n) > 1 {
		flag = "--servers"
	}
	args := []string{"hetzner", "setup", flag, strings.Join(n, ","), "--name", v[2], "--confirm", strings.Join(a, ",")}
	if len(n) > 1 {
		args = append(args, "--replicated-storage") // or the data of an app is gone with its server
	}
	if (v[4] == "") != (v[5] == "") {
		return func() tea.Msg { return toastMsg{text: "The domain needs both, the token and the address", bad: true} }
	}
	if v[3] == "no" && v[5] != "" {
		return func() tea.Msg { return toastMsg{text: "The domain is set up together with the template", bad: true} }
	}
	var more [][]string
	if v[3] == "yes" {
		template := []string{"production", "setup"}
		if v[5] != "" {
			template = append(template, "--domain", v[5])
		}
		more = [][]string{template, {"install"}, {"production", "up"}}
	} else {
		args = append(args, "--install")
	}
	return openJob(jobSpec{title: "Set up " + v[2], args: args, more: more, env: []string{"CLOUDFLARE_API_TOKEN=" + v[4]}, reload: true, danger: true, word: v[2],
		ask: "Everything on " + strings.Join(a, ", ") + " is deleted.", done: "Next: Apps"})
}

func offersForm(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	return form("Offers", "Dedicated servers at Hetzner", "Prices as Robot reports them for your account, with VAT and IPv4 address. Looking costs nothing.", "Search",
		[]field{{label: "Where", value: "auction, by the hour", options: []string{"auction, by the hour", "new servers"}}, {label: "Memory in GB", note: "at least", value: "64", check: whole},
			{label: "At most per month", note: "in euros", value: "60", check: whole}, {label: "Country", value: "any", options: []string{"any", "DE", "FI"}}, {label: "Setup fee", value: "none", options: []string{"none", "allowed"}}},
		func(v []string) tea.Cmd { return open("offers", offersPage(v)) })(cfg, path)
}

func offersPage(v []string) openFunc {
	market := strings.HasPrefix(v[0], "auction")
	return browse("Offers", "Asking Hetzner …", func(cfg runtimeConfig, _ string) (browserData, error) {
		o, err := hetznerClient(cfg)
		if errors.Is(err, hetzner.ErrNoCredentials) {
			return notConnected(), nil
		}
		if err != nil {
			return browserData{}, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		list, err := o.Client.Offers(ctx, market)
		if err != nil {
			return browserData{}, err
		}
		f := hetzner.Filter{NoSetupFee: v[4] == "none", Limit: 60}
		f.MinRAM, _ = strconv.ParseFloat(v[1], 64)
		f.MaxPrice, _ = strconv.ParseFloat(v[2], 64)
		if v[3] != "any" {
			f.Country = v[3]
		}
		d := browserData{empty: "Nothing matches. Try less memory or a higher price.", columns: []ui.Column{{Title: "Month", Right: true}, {Title: "Hour", Right: true}, {Title: "Setup", Right: true}, {Title: "Memory", Right: true}, {Title: "Processor"}, {Title: "Where", Drop: 1}}}
		for _, x := range f.Apply(list) {
			row := browserRow{cells: []string{ui.C(ui.White, fmt.Sprintf("%.2f %s", x.Monthly, x.Currency)), fmt.Sprintf("%.4f", x.Hourly), fmt.Sprintf("%.2f", x.Setup), fmt.Sprintf("%d GB", x.RAMGB), x.CPU, x.Location}, detail: ui.C(ui.Dim, x.Drives)}
			if x.Unsuitable != "" {
				row.detail = ui.C(ui.Amber, "Does not fit: "+x.Unsuitable)
			} else {
				row.actions = []rowAction{{label: "Test the order", note: "costs nothing", do: func() tea.Cmd { return orderInTerminal(x, false) }},
					{label: "Order it", note: fmt.Sprintf("%.2f %s a month, %.2f setup", x.Monthly, x.Currency, x.Setup), danger: true, do: func() tea.Cmd { return orderInTerminal(x, true) }}}
			}
			d.rows = append(d.rows, row)
		}
		d.sub = plural(len(d.rows), "offer")
		return d, nil
	})
}

// orderInTerminal hands the terminal to “proxkube hetzner order”. It shows the
// price and wants the name of the offer typed in.
func orderInTerminal(x hetzner.Offer, buy bool) tea.Cmd {
	return open("order", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
		exe, err := os.Executable()
		if err != nil {
			return job(jobSpec{title: "Order", fn: func(func(string)) error { return err }})(cfg, path)
		}
		cmdline := []string{"--config", path, "hetzner", "order", "--product", x.ID}
		if x.Market {
			cmdline = append(cmdline, "--auction")
		} else if x.Location != "" {
			cmdline = append(cmdline, "--location", x.Location)
		}
		if buy {
			cmdline = append(cmdline, "--buy")
		}
		cmd := exec.Command(exe, cmdline...) //nolint:gosec // our own program
		scr, _ := report("Order", "The order is asked for in the terminal …", func(runtimeConfig, string) (reportData, error) {
			return reportData{draw: func(w int) []string {
				return ui.Wrap("You find your orders under Cluster → Rented servers. If you are not sure whether an order went through, look into Robot first: an order is never repeated by itself.", w)
			}}, nil
		})(cfg, path)
		return scr, tea.Sequence(tea.ExecProcess(pauseAfter(cmd), func(error) tea.Msg { return nil }), func() tea.Msg { return resumedMsg{} })
	})
}

// pauseAfter keeps the output of a command on the screen until Enter.
func pauseAfter(cmd *exec.Cmd) *exec.Cmd {
	sh := exec.Command("sh", append([]string{"-c", `"$@"; echo; printf 'Press Enter to go back '; read _`, "sh"}, cmd.Args...)...) //nolint:gosec // arguments are passed on, not interpreted
	return sh
}

var openOrders = browse("Orders", "Asking Hetzner …", func(cfg runtimeConfig, _ string) (browserData, error) {
	o, err := hetznerClient(cfg)
	if errors.Is(err, hetzner.ErrNoCredentials) {
		return notConnected(), nil
	}
	if err != nil {
		return browserData{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	list, err := o.Refresh(ctx)
	d := browserData{sub: "From this computer", empty: "No orders from this computer.", columns: []ui.Column{{Title: "When"}, {Title: "Server"}, {Title: "State"}, {Title: "Address"}, {Title: "Month", Right: true, Drop: 1}}}
	for i := len(list) - 1; i >= 0; i-- {
		r := list[i]
		d.rows = append(d.rows, browserRow{cells: []string{r.Time.Local().Format("2006-01-02 15:04"), ui.Raw(ui.White, r.Name), strings.TrimSpace(r.State + " " + r.Status), r.IP, fmt.Sprintf("%.2f %s", r.Monthly, r.Currency)}})
	}
	return d, err
})
