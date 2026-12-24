package core

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"
)

// WaitForTCP polls host:port until it accepts a connection or the deadline passes.
func WaitForTCP(ctx context.Context, host string, port int, timeout, interval time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var lastErr error
	for {
		dialer := net.Dialer{Timeout: 4 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	return fmt.Errorf("timeout after %s: %w", timeout, lastErr)
}
