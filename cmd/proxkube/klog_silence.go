package main

import (
	"flag"
	"io"

	"github.com/go-logr/logr"
	"k8s.io/klog/v2"
)

// Silence klog globally at process start. client-go logs throttling warnings,
// retry-backoff messages, and transport errors (e.g. context-deadline-exceeded
// during Cluster Health fan-out) to stderr via klog. Bubbletea's alternate
// screen does not capture stderr, so those writes leak through TUI rendering
// as stray lines — most visibly mid-spinner on Cluster Health. We don't
// surface klog to CLI users either: actionable errors already flow through
// the normal Go error-return path.
func init() {
	klog.SetLogger(logr.Discard())
	klog.SetOutput(io.Discard)

	fs := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(fs)
	_ = fs.Set("logtostderr", "false")
	_ = fs.Set("alsologtostderr", "false")
	_ = fs.Set("stderrthreshold", "FATAL")
}
