// Package node gives the phone its public web address, using Tailscale (sign-in, HTTPS certificate and
// the "Funnel" relay that lets any browser reach the phone).
package node

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/tsnet"

	"sanctuary/media"
)

func init() {
	envknob.SetNoLogsNoSupport() // don't send diagnostic logs to Tailscale
	// Recover from lost packets the modern way. Tailscale leaves it off because it can stumble on some networks, but
	// sending over a simulated cellular link was up to twice as fast with it (see docs/speed.md).
	envknob.Setenv("TS_NETSTACK_ENABLE_RACK", "true")
}

// Status is what the app shows. Phase is one of: off, starting, signin, approve, enable, certificate, online, retrying.
type Status struct {
	Phase   string `json:"phase"`
	Link    string `json:"link"` // page to open for signin / approve / enable
	URL     string `json:"url"`  // the public address
	Problem string `json:"problem"`
	Linked  bool   `json:"linked"` // while online: whether the connection to Tailscale is up right now
	Reach   string `json:"reach"`  // while online: "" not tried yet, "yes" or "no": can the internet open the address?
	Why     string `json:"why"`    // when Reach is "no"
	media.Stats
}

// Node keeps the site online until Stop, rebuilding the connection whenever it breaks.
type Node struct {
	site  *media.Server
	state string

	mu     sync.Mutex
	status Status
	ts     *tsnet.Server
	kick   context.CancelFunc // drops the current connection so the loop builds a new one

	stop context.CancelFunc
	done chan struct{}
}

// ear lets auto sync listen to movies. It may be nil.
func Start(c media.Config, ear media.Ear) *Node {
	ctx, cancel := context.WithCancel(context.Background())
	n := &Node{site: media.New(c), state: filepath.Join(c.StateDir, "network"), stop: cancel, done: make(chan struct{})}
	n.site.Ear = ear
	n.set("starting", "", "")
	go n.loop(ctx)
	return n
}

func (n *Node) Site() *media.Server { return n.site }

func (n *Node) Status() Status {
	n.mu.Lock()
	st := n.status
	n.mu.Unlock()
	st.Stats = n.site.Stats()
	return st
}

func (n *Node) Stop() {
	n.stop()
	select {
	case <-n.done:
	case <-time.After(8 * time.Second):
	}
}

// NetworkChanged is called when the phone moves between Wi-Fi and cellular.
func (n *Node) NetworkChanged(iface string) {
	setDefaultInterface(iface)
	n.mu.Lock()
	ts := n.ts
	n.mu.Unlock()
	if ts == nil {
		return
	}
	if sys := ts.Sys(); sys != nil {
		if mon, ok := sys.NetMon.GetOK(); ok {
			mon.InjectEvent()
		}
	}
}

// Reconnect starts the connection over. Used after iOS had the app paused, since its sockets are dead by then.
func (n *Node) Reconnect() {
	n.mu.Lock()
	kick := n.kick
	n.mu.Unlock()
	if kick != nil {
		kick()
	}
}

func (n *Node) set(phase, link, problem string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.status.Phase, n.status.Link, n.status.Problem = phase, link, problem
}

func (n *Node) loop(ctx context.Context) {
	defer close(n.done)
	wait := 2 * time.Second
	for ctx.Err() == nil {
		began := time.Now()
		session, kick := context.WithCancel(ctx)
		n.mu.Lock()
		n.kick = kick
		n.mu.Unlock()
		err := n.run(session)
		kicked := session.Err() != nil
		kick()
		if ctx.Err() != nil {
			break
		}
		if kicked || err == nil {
			n.set("starting", "", "")
			wait = 2 * time.Second
			continue
		}
		if time.Since(began) > time.Minute {
			wait = 2 * time.Second
		}
		n.set("retrying", "", err.Error())
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
	n.set("off", "", "")
}

// run brings the site online and returns when the connection ends.
func (n *Node) run(ctx context.Context) error {
	if err := os.MkdirAll(n.state, 0o700); err != nil {
		return err
	}
	ts := &tsnet.Server{Dir: n.state, Hostname: "sanctuary", UserLogf: func(string, ...any) {}}
	n.mu.Lock()
	n.ts = ts
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.ts = nil
		n.mu.Unlock()
		ts.Close()
	}()

	lc, err := ts.LocalClient() // starts it
	if err != nil {
		return err
	}

	// Walk through sign-in and permission, showing the page to open whenever a person has to do something.
	var domain string
	for domain == "" {
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil {
			return err
		}
		switch st.BackendState {
		case ipn.Running.String():
			if st.Self == nil {
				break
			}
			if err := ipn.CheckFunnelAccess(443, st.Self); err != nil || len(st.CertDomains) == 0 {
				link := "https://login.tailscale.com/admin/dns"
				if q, qerr := lc.QueryFeature(ctx, "funnel"); qerr == nil && q.URL != "" {
					link = q.URL
				}
				n.set("enable", link, "")
				break
			}
			domain = st.CertDomains[0]
			continue
		case ipn.NeedsMachineAuth.String():
			n.set("approve", "https://login.tailscale.com/admin/machines", "")
		case ipn.NeedsLogin.String():
			if st.AuthURL != "" {
				n.set("signin", st.AuthURL, "")
			}
		case ipn.Starting.String():
			n.set("starting", "", "")
		}
		if err := sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}

	n.mu.Lock()
	n.status.URL = "https://" + domain
	n.mu.Unlock()
	n.set("certificate", "", "")
	certCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	_, _, err = lc.CertPair(certCtx, domain)
	cancel()
	if err != nil {
		return fmt.Errorf("getting the security certificate: %w", err)
	}

	ln, err := ts.ListenFunnel("tcp", ":443")
	if err != nil {
		return err
	}
	web := n.site.HTTPServer(visitor)
	failed := make(chan error, 1)
	go func() { failed <- web.Serve(ln) }()
	defer web.Close()
	n.set("online", "", "")
	n.mu.Lock()
	n.status.Linked, n.status.Reach, n.status.Why = true, "", ""
	n.mu.Unlock()
	watch, done := context.WithCancel(ctx)
	defer done()
	unreachable := make(chan struct{}, 1)
	go n.watchReach(watch, domain, unreachable)

	// Stay here while it works. If the connection to Tailscale stays lost for a while, start over.
	lost := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failed:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-unreachable:
			return errors.New("the address stopped answering, reconnecting")
		case <-time.After(10 * time.Second):
		}
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil {
			return err
		}
		good := st.BackendState == ipn.Running.String() && st.Self != nil && st.Self.Online
		if st.BackendState == ipn.NeedsLogin.String() {
			return errors.New("signed out of Tailscale")
		}
		n.mu.Lock()
		n.status.Linked = good
		n.mu.Unlock()
		if good {
			lost = 0
		} else if lost++; lost >= 9 {
			return errors.New("lost the connection, reconnecting")
		}
	}
}

// watchReach keeps checking that the address opens from the internet. If it worked and then stays broken, it says so.
func (n *Node) watchReach(ctx context.Context, domain string, unreachable chan<- struct{}) {
	worked, failures := false, 0
	for {
		err := probe(ctx, domain)
		if ctx.Err() != nil {
			return
		}
		pause := 5 * time.Minute
		n.mu.Lock()
		if err == nil {
			worked, failures = true, 0
			n.status.Reach, n.status.Why = "yes", ""
		} else {
			failures++
			n.status.Reach, n.status.Why = "no", err.Error()
			pause = 20 * time.Second
		}
		n.mu.Unlock()
		if worked && failures >= 5 {
			unreachable <- struct{}{}
			return
		}
		if sleep(ctx, pause) != nil {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// visitor finds the real address behind a connection: through Funnel every visitor seems to come from the relay.
func visitor(c net.Conn) string {
	addr := c.RemoteAddr().String()
	if t, ok := c.(*tls.Conn); ok {
		c = t.NetConn()
	}
	if f, ok := c.(*ipn.FunnelConn); ok {
		addr = f.Src.String()
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return strings.TrimSpace(addr)
	}
	return host
}
