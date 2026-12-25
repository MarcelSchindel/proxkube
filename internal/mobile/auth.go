package mobile

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "__Host-proxkube"
	sessionTTL    = 180 * 24 * time.Hour
	// failed logins allowed per window (all clients together)
	loginAttempts = 10
	loginWindow   = 10 * time.Minute
)

// auth checks the access code and issues signed session cookies. The signing
// key is derived from the code, so a new code logs every device out.
type auth struct {
	code []byte // normalised
	key  []byte
	now  func() time.Time

	mu       sync.Mutex
	failures []time.Time
}

func newAuth(code string) *auth {
	c := normalizeCode(code)
	return &auth{code: []byte(c), key: sign([]byte(c), "proxkube-mobile session key"), now: time.Now}
}

// normalizeCode ignores case, spaces and dashes ("abcd-efgh" = "ABCDEFGH").
func normalizeCode(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToUpper(s))
}

func sign(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

type loginResult int

const (
	loginOK loginResult = iota
	loginWrong
	loginLocked
)

func (a *auth) login(code string) loginResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	cutoff := a.now().Add(-loginWindow)
	kept := a.failures[:0]
	for _, t := range a.failures {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	a.failures = kept
	if len(a.failures) >= loginAttempts {
		return loginLocked
	}
	if len(a.code) == 0 || !hmac.Equal([]byte(normalizeCode(code)), a.code) {
		a.failures = append(a.failures, a.now())
		return loginWrong
	}
	return loginOK
}

func (a *auth) cookie() *http.Cookie {
	exp := strconv.FormatInt(a.now().Add(sessionTTL).Unix(), 10)
	return &http.Cookie{
		Name: sessionCookie, Value: exp + "." + base64.RawURLEncoding.EncodeToString(sign(a.key, exp)),
		Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	}
}

func (a *auth) valid(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	exp, mac, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || !hmac.Equal(got, sign(a.key, exp)) {
		return false
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && a.now().Before(time.Unix(unix, 0))
}
