package mobile

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Problem is something that needs attention. ID is stable while it lasts and
// starts with the source it comes from ("k8s", "pve", "certs", "backups").
type Problem struct {
	ID       string `json:"id"`
	Critical bool   `json:"critical"`
	DE       string `json:"de"`
	EN       string `json:"en"`

	hold time.Duration // how long it must last before a notification is sent
}

const (
	certWarn    = 14 * 24 * time.Hour
	storageWarn = 0.90
)

type problemList []Problem

func (l *problemList) add(id string, critical bool, hold time.Duration, de, en string, args ...any) {
	*l = append(*l, Problem{ID: id, Critical: critical, hold: hold, DE: fmt.Sprintf(de, args...), EN: fmt.Sprintf(en, args...)})
}

func findProblems(s *State) []Problem {
	out := problemList{}
	out.nodes(s)
	out.workloads(s)
	out.maintenance(s)
	if s.Errors["pve"] != "" {
		out.add("api:pve", false, 5*time.Minute, "Proxmox ist nicht erreichbar", "Proxmox cannot be reached")
	}
	if s.PVE != nil {
		out.proxmox(s)
	}
	return out
}

func (l *problemList) nodes(s *State) {
	for _, n := range s.Nodes {
		if !n.Ready {
			l.add("k8s:node:"+n.Name, true, time.Minute, "Node %s ist ausgefallen", "Node %s is down", n.Name)
			continue
		}
		if len(n.Warn) > 0 {
			l.add("k8s:pressure:"+n.Name, false, 5*time.Minute, "Node %s meldet %s", "Node %s reports %s", n.Name, strings.Join(n.Warn, ", "))
		}
	}
}

func (l *problemList) workloads(s *State) {
	for _, a := range s.Apps {
		id := "k8s:app:" + a.NS + "/" + a.Kind + "/" + a.Name
		why := ""
		if a.Reason != "" {
			why = " (" + a.Reason + ")"
		}
		switch {
		case a.Want > 0 && a.Ready == 0:
			l.add(id, true, 5*time.Minute, "%s läuft nicht%s", "%s is not running%s", a.Name, why)
		case a.Ready < a.Want:
			l.add(id, false, 10*time.Minute, "%s: nur %d von %d bereit%s", "%s: only %d of %d ready%s", a.Name, a.Ready, a.Want, why)
		}
	}
	for _, v := range s.Volumes {
		if v.Phase == "Lost" {
			l.add("k8s:volume:"+v.NS+"/"+v.Name, true, 5*time.Minute, "Volume %s/%s ist verloren", "Volume %s/%s is lost", v.NS, v.Name)
		}
	}
}

func (l *problemList) maintenance(s *State) {
	for _, c := range s.Certs {
		if !c.Expires.IsZero() && c.Expires.Sub(s.Time) < certWarn {
			days := max(0, int(c.Expires.Sub(s.Time).Hours()/24))
			l.add("certs:"+c.Name, days < 3, time.Minute, "Zertifikat %s läuft in %d Tagen ab", "Certificate %s expires in %d days", c.Name, days)
		}
	}
	if s.AppBackup != nil && s.AppBackup.Failed {
		l.add("appbackup:run", false, time.Minute, "Die Sicherung der Apps ist fehlgeschlagen", "The backup of the apps failed")
	}
	if len(s.Backups) > 0 {
		if b := s.Backups[0]; strings.Contains(b.Phase, "Failed") {
			l.add("backups:"+b.Name, false, time.Minute, "Backup %s ist fehlgeschlagen", "Backup %s failed", b.Name)
		}
	}
}

func (l *problemList) proxmox(s *State) {
	for _, h := range s.PVE.Hosts {
		if !h.Online {
			l.add("pve:host:"+h.Name, true, time.Minute, "Proxmox-Host %s ist ausgefallen", "Proxmox host %s is down", h.Name)
		}
	}
	for _, g := range s.PVE.Guests {
		if !g.Running && slices.ContainsFunc(s.Nodes, func(n Node) bool { return n.Name == g.Name }) {
			l.add(fmt.Sprintf("pve:guest:%d", g.ID), true, 2*time.Minute, "Cluster-VM %s läuft nicht", "Cluster VM %s is not running", g.Name)
		}
	}
	for _, st := range s.PVE.Storages {
		if used := float64(st.Used) / float64(st.Max); used >= storageWarn {
			name := st.Name
			if st.Host != "" {
				name += " (" + st.Host + ")"
			}
			l.add("pve:storage:"+st.Host+"/"+st.Name, used >= 0.97, 5*time.Minute, "Speicher %s ist zu %d %% voll", "Storage %s is %d %% full", name, int(used*100))
		}
	}
}
