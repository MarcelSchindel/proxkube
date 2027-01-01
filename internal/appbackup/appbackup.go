// Package appbackup saves the data of the apps outside the cluster, encrypted
// with restic, and brings single apps back. One half runs in the cluster
// (runner.go, started by a CronJob or by a Job of proxkube), the other half
// sets it up from the user's computer (setup.go).
package appbackup

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Names in the cluster.
const (
	Namespace = "proxkube-backup"
	// a tag of the package that exists already: a new one would begin private,
	// and clusters could not load it
	Image = "ghcr.io/marcelschindel/proxkube-mobile:backup"

	targetSecret = "target"   // how to reach the backup, and its password
	settingsKey  = "settings" // key in that Secret
	resultMap    = "last-run" // ConfigMap with the result of the last run
	resultKey    = "result"
	specSecret   = "restored-app" // specification of a custom app, see Runner.Spec
	cronName     = "app-backup"
	account      = "proxkube-backup"
	appRole      = "proxkube-backup-app"

	// replicasKept marks a workload that was stopped, with its number of pods.
	// Whoever finds it starts the workload again.
	replicasKept = "proxkube.io/backup-replicas"
	// halfDone marks a workload in the middle of a restore.
	halfDone = "proxkube.io/restore-unfinished"
)

// Kinds of targets.
const (
	NFS  = "nfs"
	SFTP = "sftp"
	S3   = "s3"
)

// Target is where the backups go.
type Target struct {
	Kind string `json:"kind"`
	// NFS
	Server string `json:"server,omitempty"`
	Path   string `json:"path,omitempty"`
	// what restic calls the place
	Repo string `json:"repo"`
}

// Settings is what the runner needs to know.
type Settings struct {
	Target  Target   `json:"target"`
	Cluster string   `json:"cluster"`
	Apps    []string `json:"apps"` // namespaces
	Daily   int      `json:"daily"`
	Weekly  int      `json:"weekly"`
	Monthly int      `json:"monthly"`
	Image   string   `json:"image"`
}

// AppResult is how the last backup of one app ended.
type AppResult struct {
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	LastGood time.Time `json:"lastGood,omitzero"`
	Stopped  int       `json:"stoppedSeconds,omitempty"` // how long the app was away
	Bytes    int64     `json:"bytes,omitempty"`
}

// Result is how the last run ended.
type Result struct {
	Started time.Time            `json:"started"`
	Ended   time.Time            `json:"ended,omitzero"`
	Error   string               `json:"error,omitempty"` // of the run as a whole
	Apps    map[string]AppResult `json:"apps"`
}

// Failed lists the apps without a good backup in the last run.
func (r Result) Failed() []string {
	var out []string
	for n, a := range r.Apps {
		if !a.OK {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// Backup is one state of an app that can be brought back.
type Backup struct {
	App     string    `json:"app"`
	Run     string    `json:"run"`
	Time    time.Time `json:"time"`
	Volumes []string  `json:"volumes"`
	Bytes   int64     `json:"bytes"`
	// Before says that it was made before an earlier state was brought back or
	// the app was updated.
	Before string `json:"before,omitempty"`
}

// ParseTarget reads the address the user gives: nas:/volume1/backup,
// user@host:/path or https://server/bucket.
func ParseTarget(kind, address, cluster string) (Target, error) {
	address = strings.TrimSpace(address)
	if strings.ContainsAny(address, " \t\n'\"`$;|&<>\\") {
		return Target{}, fmt.Errorf("%q contains characters that are not allowed", address)
	}
	folder := "proxkube-" + cluster
	switch kind {
	case NFS:
		server, p, ok := strings.Cut(address, ":")
		if !ok || server == "" || !strings.HasPrefix(p, "/") {
			return Target{}, fmt.Errorf("the address of the NAS looks like 192.168.1.5:/volume1/backup")
		}
		return Target{Kind: NFS, Server: server, Path: path.Clean(p), Repo: "/repo/" + folder}, nil
	case SFTP:
		return sftpTarget(address, folder)
	case S3:
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
			return Target{}, fmt.Errorf("the address looks like https://s3.example.com/bucket")
		}
		return Target{Kind: S3, Server: u.Host, Repo: "s3:" + u.Scheme + "://" + u.Host + "/" + strings.Trim(u.Path, "/") + "/" + folder}, nil
	}
	return Target{}, fmt.Errorf("unknown kind of target %q, use %s, %s or %s", kind, NFS, SFTP, S3)
}

func sftpTarget(address, folder string) (Target, error) {
	who, p, ok := strings.Cut(address, ":")
	user, host, at := strings.Cut(who, "@")
	if !ok || !at || user == "" || host == "" {
		return Target{}, fmt.Errorf("the address looks like user@192.168.1.5:/path, with a port user@192.168.1.5:2222/path")
	}
	port := "22"
	if !strings.HasPrefix(p, "/") {
		if port, p, ok = strings.Cut(p, "/"); !ok {
			return Target{}, fmt.Errorf("the path is missing in %s", address)
		}
		p = "/" + p
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return Target{}, fmt.Errorf("%s is not a port", port)
	}
	return Target{Kind: SFTP, Server: host + ":" + port, Repo: "sftp://" + user + "@" + host + ":" + port + "/" + path.Join(path.Clean(p), folder)}, nil
}

// sshOptions make restic use our key and only the host we know.
const sshOptions = "sftp.args=-i /creds/ssh-key -o UserKnownHostsFile=/creds/known-hosts -o StrictHostKeyChecking=yes -o IdentitiesOnly=yes -o ServerAliveInterval=30"
