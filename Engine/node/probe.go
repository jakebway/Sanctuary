package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// Public address books that answer over HTTPS. The phone's own one can insist for a long time that a brand-new
// address doesn't exist, which made the app say "not reachable" while everybody else could open it.
var addressBooks = []string{"https://1.1.1.1/dns-query", "https://dns.google/resolve"}

// lookup asks the public address books where domain is.
func lookup(ctx context.Context, domain string) ([]string, error) {
	var problem error
	for _, book := range addressBooks {
		ips, err := ask(ctx, book, domain)
		if err == nil {
			return ips, nil
		}
		problem = err
	}
	return nil, problem
}

func ask(ctx context.Context, book, domain string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", book+"?type=A&name="+domain, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var answer struct {
		Answer []struct {
			Type int
			Data string
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&answer); err != nil {
		return nil, err
	}
	var ips []string
	for _, a := range answer.Answer {
		if a.Type == 1 && net.ParseIP(a.Data) != nil {
			ips = append(ips, a.Data)
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("the new address isn't listed on the internet yet")
	}
	return ips, nil
}

// probe opens our own site the way a stranger's browser would: out to the internet and back in.
func probe(ctx context.Context, domain string) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ips, err := lookup(ctx, domain)
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if err = visit(ctx, domain, ip); err == nil {
			return nil
		}
	}
	return err
}

func visit(ctx context.Context, domain, ip string) error {
	road := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 10 * time.Second}
			return d.DialContext(ctx, network, net.JoinHostPort(ip, "443"))
		},
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+domain+"/healthz", nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Transport: road, Timeout: 12 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 100))
	if string(body) != "sanctuary ok" {
		return fmt.Errorf("unexpected answer (%s)", res.Status)
	}
	return nil
}
