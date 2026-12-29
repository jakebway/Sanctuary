package node

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"sanctuary/media"
)

// Starts the real thing and waits until it asks a person to sign in. Nobody signs in, so nothing is created.
func TestReachesSignIn(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("needs the internet")
	}
	n := Start(media.Config{MediaDir: t.TempDir(), StateDir: t.TempDir(), Password: "x", Secret: "x"}, nil)
	defer n.Stop()
	for range 60 {
		st := n.Status()
		if st.Phase == "signin" {
			if !strings.HasPrefix(st.Link, "https://login.tailscale.com/") {
				t.Fatalf("odd sign-in link")
			}
			n.Reconnect() // must come back to the same point
			time.Sleep(3 * time.Second)
			for range 60 {
				if n.Status().Phase == "signin" {
					return
				}
				time.Sleep(time.Second)
			}
			t.Fatalf("did not recover: %+v", n.Status())
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("never asked to sign in: %+v", n.Status())
}

func TestLookup(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("needs the internet")
	}
	for _, book := range addressBooks {
		if ips, err := ask(context.Background(), book, "tailscale.com"); err != nil || len(ips) == 0 {
			t.Errorf("%s: %v %v", book, ips, err)
		}
		if _, err := ask(context.Background(), book, "no-such-name.tailscale.com"); err == nil {
			t.Errorf("%s: found an address that doesn't exist", book)
		}
	}
}
