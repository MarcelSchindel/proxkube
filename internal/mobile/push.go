package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// StateSecret is the only Secret the app may read and write: its push keys and
// the registered devices.
const (
	StateSecret    = "mobile-state"
	stateSecretKey = "state.json"
	maxDevices     = 20
)

type device struct {
	webpush.Subscription
	Lang string `json:"lang"`
}

type pushState struct {
	Private string               `json:"private"`
	Public  string               `json:"public"`
	Devices []device             `json:"devices"`
	Alerts  map[string]time.Time `json:"alerts"` // problem ID → when it was reported
	Seeded  bool                 `json:"seeded"` // false until the first state was seen
}

// pusher sends notifications about new and solved problems.
type pusher struct {
	secrets  func() secretClient
	http     webpush.HTTPClient
	now      func() time.Time
	mu       sync.Mutex
	st       pushState
	since    map[string]time.Time // problem ID → first seen
	texts    map[string]Problem   // last known texts, for "solved" messages
	goneOnce map[string]bool      // missing in the last state; twice = solved
}

type secretClient interface {
	Get(ctx context.Context, name string, opts metav1.GetOptions) (*corev1.Secret, error)
	Update(ctx context.Context, s *corev1.Secret, opts metav1.UpdateOptions) (*corev1.Secret, error)
}

func newPusher(ctx context.Context, k8s kubernetes.Interface, ns string) (*pusher, error) {
	p := &pusher{
		secrets: func() secretClient { return k8s.CoreV1().Secrets(ns) },
		http:    &http.Client{Timeout: 20 * time.Second},
		now:     time.Now,
		since:   map[string]time.Time{}, texts: map[string]Problem{}, goneOnce: map[string]bool{},
	}
	sec, err := p.secrets().Get(ctx, StateSecret, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("push state: %w", err)
	}
	if raw := sec.Data[stateSecretKey]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &p.st); err != nil {
			return nil, fmt.Errorf("push state: %w", err)
		}
	}
	if p.st.Alerts == nil {
		p.st.Alerts = map[string]time.Time{}
	}
	if p.st.Private == "" {
		if p.st.Private, p.st.Public, err = webpush.GenerateVAPIDKeys(); err != nil {
			return nil, err
		}
		if err := p.save(ctx); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *pusher) save(ctx context.Context) error {
	raw, err := json.Marshal(p.st)
	if err != nil {
		return err
	}
	sec, err := p.secrets().Get(ctx, StateSecret, metav1.GetOptions{})
	if err != nil {
		return err
	}
	sec.Data = map[string][]byte{stateSecretKey: raw}
	_, err = p.secrets().Update(ctx, sec, metav1.UpdateOptions{})
	return err
}

// pushHosts are the push services of the browsers. The endpoint comes from the
// client; without this list the server could be pointed at any address.
var pushHosts = []string{".push.apple.com", "fcm.googleapis.com", "updates.push.services.mozilla.com", ".notify.windows.com"}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return false
	}
	return slices.ContainsFunc(pushHosts, func(h string) bool {
		return u.Host == h || h[0] == '.' && strings.HasSuffix(u.Host, h)
	})
}

func (p *pusher) subscribe(ctx context.Context, d device) error {
	if !validEndpoint(d.Endpoint) || d.Keys.Auth == "" || d.Keys.P256dh == "" {
		return errBadRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remove(d.Endpoint)
	p.st.Devices = append(p.st.Devices, d)
	if n := len(p.st.Devices); n > maxDevices {
		p.st.Devices = p.st.Devices[n-maxDevices:]
	}
	return p.save(ctx)
}

func (p *pusher) unsubscribe(ctx context.Context, endpoint string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remove(endpoint)
	return p.save(ctx)
}

func (p *pusher) remove(endpoint string) {
	p.st.Devices = slices.DeleteFunc(p.st.Devices, func(d device) bool { return d.Endpoint == endpoint })
}

type message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

func pick(lang, de, en string) string {
	if lang == "de" {
		return de
	}
	return en
}

// send delivers one message per device and forgets devices that are gone.
// The caller holds p.mu.
func (p *pusher) send(ctx context.Context, text func(lang string) message) (sent int) {
	for _, d := range slices.Clone(p.st.Devices) {
		body, err := json.Marshal(text(d.Lang))
		if err != nil {
			continue
		}
		resp, err := webpush.SendNotificationWithContext(ctx, body, &d.Subscription, &webpush.Options{
			HTTPClient: p.http, Subscriber: "https://proxkube.dev", TTL: 24 * 3600, Urgency: webpush.UrgencyHigh,
			VAPIDPublicKey: p.st.Public, VAPIDPrivateKey: p.st.Private,
		})
		if err != nil {
			log.Printf("push: %v", err)
			continue
		}
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound:
			p.remove(d.Endpoint)
		case resp.StatusCode/100 == 2:
			sent++
		default:
			log.Printf("push: service answered %s", resp.Status)
		}
	}
	return sent
}

func (p *pusher) test(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.send(ctx, func(lang string) message {
		return message{"proxkube", pick(lang, "Mitteilungen funktionieren.", "Notifications work.")}
	})
	if n == 0 {
		return errors.New("no device could be reached")
	}
	return nil
}

// update compares the problems with what was already reported. Problems must
// last for their hold time before they are reported, and be gone twice in a row
// before they count as solved. Nothing counts as solved while its source is down.
func (p *pusher) update(ctx context.Context, s *State) {
	p.mu.Lock()
	defer p.mu.Unlock()
	current := map[string]bool{}
	for _, pr := range s.Problems {
		current[pr.ID] = true
	}
	raised := p.raise(s.Problems)
	solved := p.solve(s, current)
	changed := len(raised)+len(solved) > 0 || !p.st.Seeded
	p.st.Seeded = true
	if len(raised) > 0 {
		p.send(ctx, func(lang string) message { return alertMessage(s.Cluster, lang, raised, false) })
	}
	if len(solved) > 0 {
		p.send(ctx, func(lang string) message { return alertMessage(s.Cluster, lang, solved, true) })
	}
	if changed {
		if err := p.save(ctx); err != nil {
			log.Printf("push state: %v", err)
		}
	}
}

// raise records the problems and returns those that have to be reported now.
func (p *pusher) raise(problems []Problem) (raised []Problem) {
	now := p.now()
	for _, pr := range problems {
		delete(p.goneOnce, pr.ID)
		p.texts[pr.ID] = pr
		if _, ok := p.since[pr.ID]; !ok {
			p.since[pr.ID] = now
		}
		if _, known := p.st.Alerts[pr.ID]; known {
			continue
		}
		if !p.st.Seeded { // first start: what is already broken is visible in the app
			p.st.Alerts[pr.ID] = now
		} else if now.Sub(p.since[pr.ID]) >= pr.hold {
			p.st.Alerts[pr.ID] = now
			raised = append(raised, pr)
		}
	}
	return raised
}

// solve forgets problems that are gone and returns the reported ones among them.
func (p *pusher) solve(s *State, current map[string]bool) (solved []Problem) {
	for id := range p.since {
		if _, alerted := p.st.Alerts[id]; !current[id] && !alerted {
			delete(p.since, id)
			delete(p.texts, id)
		}
	}
	for id := range p.st.Alerts {
		source, _, _ := strings.Cut(id, ":")
		if current[id] || s.Errors[source] != "" {
			continue
		}
		if !p.goneOnce[id] {
			p.goneOnce[id] = true
			continue
		}
		if t, ok := p.texts[id]; ok {
			solved = append(solved, t)
		}
		delete(p.st.Alerts, id)
		delete(p.goneOnce, id)
		delete(p.since, id)
		delete(p.texts, id)
	}
	return solved
}

func alertMessage(cluster, lang string, ps []Problem, solved bool) message {
	lines := make([]string, 0, len(ps))
	for i, pr := range ps {
		if i == 4 && len(ps) > 5 {
			lines = append(lines, fmt.Sprintf("+ %d", len(ps)-i))
			break
		}
		lines = append(lines, pick(lang, pr.DE, pr.EN))
	}
	title := cluster
	if solved {
		title = pick(lang, "Behoben – ", "Solved – ") + cluster
	}
	return message{title, strings.Join(lines, "\n")}
}
