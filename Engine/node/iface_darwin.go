//go:build darwin

package node

import "tailscale.com/net/netmon"

func setDefaultInterface(name string) { netmon.UpdateLastKnownDefaultRouteInterface(name) }
