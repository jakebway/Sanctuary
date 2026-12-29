package media

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName  = "sanctuary"
	sessionDays = 30
	triesEach   = 8  // wrong passwords one visitor gets...
	triesAll    = 60 // ...and everyone together gets...
	tryWindow   = 10 * time.Minute
)

// gate checks passwords and remembers signed-in browsers. The sign-in cookie is signed with a key made from
// the secret and the password, so changing the password signs everybody out.
type gate struct {
	mu       sync.Mutex
	password string
	key      []byte
	wrong    map[string][]time.Time
}

func (g *gate) set(secret, password string) {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("sanctuary-session:" + password))
	g.mu.Lock()
	defer g.mu.Unlock()
	g.password, g.key, g.wrong = password, mac.Sum(nil), map[string][]time.Time{}
}

func (g *gate) sign(expiry string) string {
	mac := hmac.New(sha256.New, g.key)
	mac.Write([]byte(expiry))
	return hex.EncodeToString(mac.Sum(nil))
}

// attempt reports whether the password is right, or whether this visitor must wait.
func (g *gate) attempt(who, password string) (ok, wait bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	total := 0
	for k, times := range g.wrong {
		keep := times[:0]
		for _, t := range times {
			if time.Since(t) < tryWindow {
				keep = append(keep, t)
			}
		}
		if len(keep) == 0 {
			delete(g.wrong, k)
			continue
		}
		g.wrong[k] = keep
		total += len(keep)
	}
	if len(g.wrong[who]) >= triesEach || total >= triesAll {
		return false, true
	}
	a, b := sha256.Sum256([]byte(strings.TrimSpace(password))), sha256.Sum256([]byte(g.password))
	if g.password != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1 {
		delete(g.wrong, who)
		return true, false
	}
	g.wrong[who] = append(g.wrong[who], time.Now())
	return false, false
}

func (g *gate) cookie(secure bool) *http.Cookie {
	g.mu.Lock()
	defer g.mu.Unlock()
	expiry := time.Now().Add(sessionDays * 24 * time.Hour)
	stamp := strconv.FormatInt(expiry.Unix(), 10)
	return &http.Cookie{Name: cookieName, Value: stamp + "." + g.sign(stamp), Path: "/", Expires: expiry,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode}
}

func (g *gate) allows(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	stamp, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.password == "" || !hmac.Equal([]byte(sig), []byte(g.sign(stamp))) {
		return false
	}
	unix, err := strconv.ParseInt(stamp, 10, 64)
	return err == nil && time.Now().Unix() < unix
}
