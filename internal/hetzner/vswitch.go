package hetzner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// VSwitch is Hetzner's private network between dedicated servers. It is free.
type VSwitch struct {
	ID        int             `json:"id"`
	Name      string          `json:"name"`
	VLAN      int             `json:"vlan"`
	Cancelled json.RawMessage `json:"cancelled"`
	Servers   []struct {
		Number int    `json:"server_number"`
		Status string `json:"status"` // "ready", "in process", "failed"
	} `json:"server"`
}

const firstVLAN, lastVLAN = 4000, 4091

// EnsureVSwitch connects the servers with the vSwitch of that name, creating it
// if needed, and waits until Hetzner has switched it everywhere.
func (c *Client) EnsureVSwitch(ctx context.Context, name string, servers []int, sleep func(context.Context, time.Duration) error) (VSwitch, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	v, err := c.findOrCreateVSwitch(ctx, name)
	if err != nil {
		return VSwitch{}, err
	}
	path := fmt.Sprintf("/vswitch/%d", v.ID)
	asked := false
	for {
		v.Servers = nil // decoded anew each time
		if err := c.call(ctx, http.MethodGet, path, nil, &v); err != nil {
			return VSwitch{}, fmt.Errorf("read vSwitch: %w", err)
		}
		missing, waiting, err := v.missing(servers)
		if err != nil {
			return VSwitch{}, err
		}
		if len(missing) == 0 && !waiting {
			return v, nil
		}
		if len(missing) > 0 && !asked {
			err := c.call(ctx, http.MethodPost, path+"/server", url.Values{"server[]": missing}, nil)
			if err != nil && !isCode(err, "VSWITCH_IN_PROCESS") { // busy: ask again in the next round
				return VSwitch{}, fmt.Errorf("add servers to the vSwitch: %w", err)
			}
			asked = err == nil
		}
		if err := sleep(ctx, 10*time.Second); err != nil {
			return VSwitch{}, fmt.Errorf("the vSwitch %q was not ready within 20 minutes – run the setup again: %w", name, err)
		}
	}
}

// missing lists the servers that are not connected yet; waiting tells whether
// Hetzner is still working on one of the others.
func (v VSwitch) missing(servers []int) (missing []string, waiting bool, err error) {
	status := map[int]string{}
	for _, s := range v.Servers {
		status[s.Number] = s.Status
	}
	for _, n := range servers {
		switch status[n] {
		case "ready":
		case "":
			missing = append(missing, strconv.Itoa(n))
		case "failed":
			return nil, false, fmt.Errorf("Hetzner could not connect server %d to the vSwitch %q – check it in Robot (vSwitches)", n, v.Name) //nolint:staticcheck // proper name
		default:
			waiting = true
		}
	}
	return missing, waiting, nil
}

func (c *Client) findOrCreateVSwitch(ctx context.Context, name string) (VSwitch, error) {
	var list []VSwitch
	if err := c.call(ctx, http.MethodGet, "/vswitch", nil, &list); err != nil && !isNotFound(err) {
		return VSwitch{}, fmt.Errorf("list vSwitches: %w", err)
	}
	used := map[int]bool{}
	for _, v := range list {
		used[v.VLAN] = true
		if v.Name == name && string(v.Cancelled) != "true" {
			return v, nil
		}
	}
	for vlan := firstVLAN; vlan <= lastVLAN; vlan++ {
		if used[vlan] {
			continue
		}
		var v VSwitch
		if err := c.call(ctx, http.MethodPost, "/vswitch", url.Values{"name": {name}, "vlan": {strconv.Itoa(vlan)}}, &v); err != nil {
			return VSwitch{}, fmt.Errorf("create vSwitch: %w", err)
		}
		return v, nil
	}
	return VSwitch{}, errors.New("no free VLAN ID left for a vSwitch")
}

func isCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}
