package install

// proxmox_helpers.go — Proxmox-specific utilities: lock-error detection,
// disk-size parsing, lock-retry wrapper, VM cloud-init param builder.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// BuildVMCloudInitParams constructs the Proxmox cloud-init parameter map
// shared by stepCreateVMs and scaleOutWorkers.
func BuildVMCloudInitParams(cores, memory int, cpuType, ipConfig, user, dns string) map[string]string {
	params := map[string]string{
		"cores":     strconv.Itoa(cores),
		"memory":    strconv.Itoa(memory),
		"cpu":       strings.TrimSpace(cpuType),
		"ipconfig0": ipConfig,
		"ciuser":    strings.TrimSpace(user),
		"agent":     proxmox.Agent,
		// nach einem Neustart/Stromausfall des Proxmox-Hosts sollen die Cluster-VMs von selbst wiederkommen
		"onboot": "1",
	}
	if d := strings.TrimSpace(dns); d != "" {
		params["nameserver"] = d
		params["searchdomain"] = "local"
	}
	return params
}

// StartupOrder is the Proxmox boot order for a cluster VM: load balancers first (the API VIP),
// then control planes (etcd quorum), then workers.
func StartupOrder(role cluster.NodeRole) string {
	switch role {
	case cluster.RoleLB:
		return "order=1"
	case cluster.RoleCP:
		return "order=2"
	default:
		return "order=3"
	}
}

// IsProxmoxLockError returns true for QEMU lock-file contention errors.
func IsProxmoxLockError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "can't lock") ||
		strings.Contains(msg, "lock file") ||
		(strings.Contains(msg, "lock") && strings.Contains(msg, "timeout"))
}

// ParseDiskSizeBytes converts a Proxmox disk-size string like "10G", "512M",
// "2T" to bytes. Returns 0 and an error for relative sizes ("+N") or
// unparseable input.
func ParseDiskSizeBytes(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("cannot parse size %q", s)
	}
	type unit struct {
		suffix string
		factor int64
	}
	for _, u := range []unit{{"T", 1 << 40}, {"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}} {
		upper := strings.ToUpper(s)
		if strings.HasSuffix(upper, u.suffix) {
			n, err := strconv.ParseFloat(strings.TrimSuffix(upper, u.suffix), 64)
			if err != nil {
				return 0, err
			}
			return int64(n * float64(u.factor)), nil
		}
	}
	return strconv.ParseInt(s, 10, 64)
}

// ProxmoxRetryLock retries a Proxmox API call on "worker upid", QEMU lock-file
// contention errors, and HTTP client timeouts. Use this for VM config/resize
// operations where the PVE API can be slow under parallel load.
func ProxmoxRetryLock(ctx context.Context, r Reporter, maxAttempts int, fn func(context.Context) error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = fn(ctx)
		if err == nil {
			return nil
		}
		msg := err.Error()
		retryable := strings.Contains(msg, "worker upid") ||
			IsProxmoxLockError(err) ||
			strings.Contains(msg, "deadline exceeded") ||
			strings.Contains(msg, "Client.Timeout") ||
			strings.Contains(msg, "got timeout")
		if !retryable {
			return err
		}
		if attempt < maxAttempts {
			wait := time.Duration(attempt) * 8 * time.Second
			r.StepEvent(fmt.Sprintf("  - proxmox lock busy, retrying in %s (attempt %d/%d): %v", wait, attempt, maxAttempts, err))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	return err
}
