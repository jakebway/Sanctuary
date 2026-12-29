package lab

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"sync"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

type link struct {
	mbps    float64
	delay   time.Duration
	queue   time.Duration // how much the modem buffers before dropping
	loss    float64       // chance that a loss event starts on a packet
	burst   int           // packets lost per event
	reorder float64       // chance a packet is held back
	hold    time.Duration
}

func mk(rack bool, addr string) (*stack.Stack, *channel.Endpoint) {
	s := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol}})
	cc := tcpip.CongestionControlOption("cubic")
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &cc)
	sack := tcpip.TCPSACKEnabled(true)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	r := tcpip.TCPRecovery(0)
	if rack {
		r = tcpip.TCPRACKLossDetection
	}
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &r)
	ep := channel.New(4096, 1280, "")
	s.CreateNIC(1, ep)
	a := tcpip.AddrFromSlice([]byte{10, 0, 0, addr[0] - '0'})
	s.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: a.WithPrefix()}, stack.AddressProperties{})
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return s, ep
}

func pipe(ctx context.Context, from, to *channel.Endpoint, l link, rnd *rand.Rand) {
	next := time.Now()
	dropping := 0
	for {
		p := from.ReadContext(ctx)
		if p == nil {
			return
		}
		v := p.ToView()
		size := v.Size()
		data := append([]byte{}, v.AsSlice()...)
		v.Release()
		p.DecRef()
		now := time.Now()
		if next.Before(now) {
			next = now
		}
		if next.Sub(now) > l.queue {
			continue
		}
		next = next.Add(time.Duration(float64(size*8) / l.mbps * 1000))
		if dropping > 0 {
			dropping--
			continue
		}
		if rnd.Float64() < l.loss {
			dropping = l.burst - 1
			continue
		}
		at := next.Add(l.delay)
		if rnd.Float64() < l.reorder {
			at = at.Add(l.hold)
		}
		time.AfterFunc(time.Until(at), func() {
			pk := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(data)})
			to.InjectInbound(ipv4.ProtocolNumber, pk)
			pk.DecRef()
		})
	}
}

func run(rack bool, l link, conns int, seed int64) (mbps, worst float64) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, ea := mk(rack, "1")
	b, eb := mk(false, "2")
	go pipe(ctx, ea, eb, l, rand.New(rand.NewSource(seed)))
	back := l
	back.mbps, back.loss, back.reorder, back.queue = 100, 0, 0, time.Second
	go pipe(ctx, eb, ea, back, rand.New(rand.NewSource(seed+1)))
	ln, err := gonet.ListenTCP(b, tcpip.FullAddress{NIC: 1, Port: 80}, ipv4.ProtocolNumber)
	if err != nil {
		panic(err)
	}
	var mu sync.Mutex
	total, last, gap := 0, time.Now(), time.Duration(0)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				buf := make([]byte, 64<<10)
				for {
					n, err := c.Read(buf)
					mu.Lock()
					total += n
					gap = max(gap, time.Since(last))
					last = time.Now()
					mu.Unlock()
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	for range conns {
		go func() {
			c, err := gonet.DialContextTCP(ctx, a, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFromSlice([]byte{10, 0, 0, 2}), Port: 80}, ipv4.ProtocolNumber)
			if err != nil {
				return
			}
			io.Copy(c, zero{ctx})
		}()
	}
	const secs = 25
	time.Sleep(secs * time.Second)
	mu.Lock()
	defer mu.Unlock()
	gap = max(gap, time.Since(last))
	return float64(total*8) / secs / 1e6, gap.Seconds()
}

type zero struct{ ctx context.Context }

func (z zero) Read(p []byte) (int, error) { return len(p), z.ctx.Err() }

func TestLab(t *testing.T) {
	ms := time.Millisecond
	links := []struct {
		name string
		l    link
	}{
		{"clean 10Mbps            ", link{mbps: 10, delay: 40 * ms, queue: 200 * ms}},
		{"some loss (0.3%)        ", link{mbps: 10, delay: 40 * ms, queue: 200 * ms, loss: .003, burst: 1}},
		{"reordering (2%)         ", link{mbps: 10, delay: 40 * ms, queue: 200 * ms, reorder: .02, hold: 15 * ms}},
		{"bursts (10 pkts)        ", link{mbps: 10, delay: 40 * ms, queue: 200 * ms, loss: .0007, burst: 10}},
		{"cellular: all of it     ", link{mbps: 10, delay: 50 * ms, queue: 250 * ms, loss: .0008, burst: 5, reorder: .02, hold: 15 * ms}},
	}
	type res struct{ m, w float64 }
	out := map[string]*res{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	const seeds = 6
	for _, x := range links {
		for _, rack := range []bool{false, true} {
			for _, conns := range []int{1, 4} {
				k := fmt.Sprint(x.name, " rack=", rack, " conns=", conns)
				out[k] = &res{}
				for s := range seeds {
					wg.Add(1)
					go func() {
						defer wg.Done()
						m, w := run(rack, x.l, conns, int64(s*10+1))
						mu.Lock()
						out[k].m += m / seeds
						out[k].w = max(out[k].w, w)
						mu.Unlock()
					}()
				}
			}
		}
		wg.Wait()
	}
	for _, x := range links {
		for _, rack := range []bool{false, true} {
			for _, conns := range []int{1, 4} {
				k := fmt.Sprint(x.name, " rack=", rack, " conns=", conns)
				t.Logf("LAB %-52s %5.2f Mbps  longest pause %4.1fs", k, out[k].m, out[k].w)
			}
		}
	}
}
