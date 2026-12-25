package mobile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	policyv1 "k8s.io/api/policy/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	restartWait  = 5 * time.Minute // per pod, until the workload is complete again
	maxSnapshots = 5               // created by this app, per VM – they fill up the storage
	snapPrefix   = "mobile-"
)

var (
	errUnknown      = errors.New("not found")
	errBusy         = errors.New("already restarting")
	errTooManySnaps = fmt.Errorf("this VM already has %d snapshots from the app – delete one in Proxmox first", maxSnapshots)
)

// restart replaces the pods of a workload one after the other. It evicts them
// instead of patching the workload: that needs no write access to the workload
// (which would allow running any image) and respects PodDisruptionBudgets.
func (s *Server) restart(ctx context.Context, ns, kind, name string) error {
	app := s.findApp(ns, kind, name)
	if app == nil || len(app.Pods) == 0 {
		return errUnknown
	}
	key := ns + "/" + kind + "/" + name
	s.mu.Lock()
	if s.restarting[key] {
		s.mu.Unlock()
		return errBusy
	}
	s.restarting[key] = true
	s.mu.Unlock()
	done := func() {
		s.mu.Lock()
		delete(s.restarting, key)
		s.mu.Unlock()
	}
	uid, err := s.evict(ctx, ns, app.Pods[0].Name)
	if err != nil {
		done()
		return err
	}
	log.Printf("action: restart %s", key)
	go func() {
		defer done()
		last := app.Pods[0].Name
		for _, p := range app.Pods[1:] {
			if !s.waitReplaced(ns, kind, name, last, uid) {
				log.Printf("action: restart %s stopped: not ready after %s", key, restartWait)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			next, err := s.evict(ctx, ns, p.Name)
			cancel()
			if k8serrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				log.Printf("action: restart %s stopped: %v", key, err)
				return
			}
			last, uid = p.Name, next
		}
	}()
	return nil
}

// evict removes the pod and returns the UID it had.
func (s *Server) evict(ctx context.Context, ns, pod string) (types.UID, error) {
	p, err := s.col.k8s.CoreV1().Pods(ns).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	return p.UID, s.col.k8s.PolicyV1().Evictions(ns).Evict(ctx, &policyv1.Eviction{ObjectMeta: metav1.ObjectMeta{Name: pod, Namespace: ns}})
}

// waitReplaced waits until the evicted pod is gone and all wanted pods of the
// workload are ready again. StatefulSet pods come back under the same name.
func (s *Server) waitReplaced(ns, kind, name, pod string, uid types.UID) bool {
	ctx, cancel := context.WithTimeout(context.Background(), restartWait)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(s.poll):
		}
		p, err := s.col.k8s.CoreV1().Pods(ns).Get(ctx, pod, metav1.GetOptions{})
		gone := k8serrors.IsNotFound(err) || err == nil && p.UID != uid
		if gone && s.complete(ctx, ns, kind, name) {
			return true
		}
	}
}

// complete reports whether all wanted pods of the workload are ready.
func (s *Server) complete(ctx context.Context, ns, kind, name string) bool {
	apps := s.col.k8s.AppsV1()
	switch kind {
	case "Deployment":
		d, err := apps.Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		return err == nil && d.Status.ReadyReplicas >= replicas(d.Spec.Replicas)
	case "StatefulSet":
		d, err := apps.StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		return err == nil && d.Status.ReadyReplicas >= replicas(d.Spec.Replicas)
	case "DaemonSet":
		d, err := apps.DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		return err == nil && d.Status.NumberReady >= d.Status.DesiredNumberScheduled
	}
	return false
}

func (s *Server) findApp(ns, kind, name string) *App {
	st := s.state()
	if st == nil {
		return nil
	}
	i := slices.IndexFunc(st.Apps, func(a App) bool { return a.NS == ns && a.Kind == kind && a.Name == name })
	if i < 0 {
		return nil
	}
	return &st.Apps[i]
}

func (s *Server) findGuest(id int) *PVEGuest {
	st := s.state()
	if st == nil || st.PVE == nil {
		return nil
	}
	i := slices.IndexFunc(st.PVE.Guests, func(g PVEGuest) bool { return g.ID == id })
	if i < 0 {
		return nil
	}
	return &st.PVE.Guests[i]
}

func (s *Server) snapshot(ctx context.Context, id int) (string, error) {
	g := s.findGuest(id)
	if g == nil || !g.Snapshot {
		return "", errUnknown
	}
	snaps, err := s.col.pve.snapshots(ctx, g.Host, id)
	if err != nil {
		return "", err
	}
	own := 0
	for _, sn := range snaps {
		if strings.HasPrefix(sn.Name, snapPrefix) {
			own++
		}
	}
	if own >= maxSnapshots {
		return "", errTooManySnaps
	}
	name := snapPrefix + time.Now().UTC().Format("20060102-150405")
	log.Printf("action: snapshot %s of VM %d", name, id)
	return name, s.col.pve.createSnapshot(ctx, g.Host, id, name)
}
