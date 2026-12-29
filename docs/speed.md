# Speed

Sending from a phone has two enemies: a slow upload, and packets that get lost or arrive out of order. The second one
costs more than people expect, because each connection slows down after every hiccup.

To see what helps, Tailscale's own network code (gVisor, as pinned by Tailscale v1.106.8) sent data over a simulated
10 Mbps link for 25 seconds, six runs each. "RACK" is a newer way of noticing lost packets that Tailscale leaves off.

| Link | 1 connection | 1, RACK | 4 connections | 4, RACK |
| --- | --- | --- | --- | --- |
| Clean | 6.4 | 5.1 | 8.9 | 8.8 |
| 0.3% loss | 2.8 | 2.5 | 8.3 | 7.8 |
| 2% out of order | 1.4 | 2.6 | 5.0 | 6.6 |
| Bursts of 10 lost | 4.6 | 5.0 | 9.1 | 9.1 |
| Cellular-like (loss, bursts and reordering) | 1.1 | 2.2 | 3.8 | 5.5 |

(Mbps, average. These are simulations, not measurements of a real phone.)

So Sanctuary turns RACK on (`Engine/node/node.go`) and the website downloads over five connections (`Web/loader.js`).
If a video still needs more than the connection manages, the website switches to its smaller copy, if there is one.
