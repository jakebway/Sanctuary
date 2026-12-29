// Downloads a file in pieces over several connections at once. A phone's upload loses packets now and then, and each
// loss slows down only the connection it hits, so five together are several times faster than one (see docs/speed.md).

const PIECE = 64 * 1024;
const RUN = 8;         // pieces per request when fetching ahead. Each is handed over as soon as it has arrived.
const LANES = 5;       // browsers allow six connections per site. The sixth is for pieces needed right now.
const AHEAD = 144;     // pieces to fetch before they're asked for (9 MB)
const KEEP = 420;      // pieces to remember (26 MB)

export class Loader {
  constructor(url) {
    this.url = url;
    this.pieces = new Map();  // number -> { promise, data, request, waiting, used }
    this.requests = new Set();
    this.length = null;
    this.next = null;         // where fetching ahead has got to
    this.goal = -1;
    this.eager = false;       // fetch ahead? Off while the file is only being looked into.
    this.log = [];            // [time, bytes, busy lanes] of what arrived lately
    this.stopped = false;
  }

  async size() {
    if (this.length === null) await this.want(0, 0);
    return this.length;
  }

  /** The bytes from..to. When eager, also keeps the lanes busy with what comes after. */
  async read(from, to) {
    await this.size();
    const first = Math.floor(from / PIECE), last = Math.floor((to - 1) / PIECE);
    const waiting = this.want(first, last);
    if (this.eager) {
      if (this.next === null || first > this.next + AHEAD || first < this.goal - 2 * AHEAD) { // a jump
        for (const r of this.requests) if (!r.pieces.some((p) => p.waiting)) r.abort.abort();
        this.next = last + 1;
      }
      this.next = Math.max(this.next, last + 1);
      this.goal = last + AHEAD;
      this.fill();
    }
    const parts = await waiting;
    const out = new Uint8Array(to - from);
    parts.forEach((part, i) => {
      const start = (first + i) * PIECE;
      const a = Math.max(from, start), b = Math.min(to, start + part.length);
      out.set(part.subarray(a - start, b - start), a - from);
    });
    return out;
  }

  /** Pieces first..last, fetching right away whichever nobody is fetching yet. */
  async want(first, last) {
    const all = [];
    let run = [];
    const flush = () => { // a long stretch goes over all the free lanes
      const share = Math.ceil(run.length / Math.max(1, LANES - this.requests.size));
      while (run.length) this.request(run.splice(0, share));
    };
    for (let n = first; n <= last; n++) {
      let p = this.pieces.get(n);
      if (!p) { p = this.add(n); run.push(p); } else flush();
      p.waiting++;
      p.used = performance.now();
      all.push(p);
    }
    flush();
    try { return await Promise.all(all.map((p) => p.promise)); } finally { for (const p of all) p.waiting--; }
  }

  add(n) {
    const p = { n, data: null, waiting: 0, used: performance.now() };
    p.promise = new Promise((done, fail) => { p.done = done; p.fail = fail; });
    p.promise.catch(() => {}); // a head start nobody ends up needing may fail quietly
    this.pieces.set(n, p);
    return p;
  }

  fill() {
    const end = Math.min(this.goal, Math.floor((this.length - 1) / PIECE));
    while (!this.stopped && this.requests.size < LANES) {
      while (this.next <= end && this.pieces.has(this.next)) this.next++;
      if (this.next > end) return;
      const run = [];
      while (run.length < RUN && this.next <= end && !this.pieces.has(this.next)) run.push(this.add(this.next++));
      this.request(run);
    }
  }

  async request(pieces) {
    const r = { pieces, abort: new AbortController() };
    this.requests.add(r);
    try {
      for (let attempt = 0; pieces.some((p) => !p.data); attempt++) {
        try { await this.fetch(r, pieces.filter((p) => !p.data)); } catch (error) {
          if (r.abort.signal.aborted || error.final || attempt >= 8) throw error;
          await new Promise((go) => setTimeout(go, Math.min(8000, 300 * 2 ** attempt))); // the phone may be changing networks
        }
      }
    } catch (error) {
      for (const p of pieces) if (!p.data) { this.pieces.delete(p.n); p.fail(error); }
    }
    this.requests.delete(r);
    this.forget();
    if (this.eager) this.fill();
  }

  async fetch(r, pieces) {
    const from = pieces[0].n * PIECE, to = (pieces.at(-1).n + 1) * PIECE;
    const answer = await fetch(this.url, { headers: { Range: `bytes=${from}-${to - 1}` }, signal: r.abort.signal, cache: 'no-store' });
    if (answer.status !== 206) {
      answer.body?.cancel();
      throw Object.assign(new Error(answer.status === 401 ? 'Please sign in again.' : `The iPhone answered ${answer.status}.`), { final: answer.status < 500 });
    }
    this.length ??= Number(answer.headers.get('Content-Range').split('/')[1]);
    const reader = answer.body.getReader();
    let i = 0, part = null, at = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      this.note(value.length);
      for (let used = 0; used < value.length;) {
        const p = pieces[i];
        part ??= new Uint8Array(Math.min(PIECE, this.length - p.n * PIECE));
        const some = value.subarray(used, used + part.length - at);
        part.set(some, at);
        at += some.length;
        used += some.length;
        if (at === part.length) { p.data = part; p.done(part); part = null; at = 0; i++; }
      }
    }
    if (i < pieces.length && pieces[i].n * PIECE < this.length) throw new Error('cut short');
  }

  forget() {
    const kept = [...this.pieces.values()].filter((p) => p.data && !p.waiting);
    if (kept.length <= KEEP) return;
    kept.sort((a, b) => a.used - b.used);
    for (const p of kept.slice(0, kept.length - KEEP)) this.pieces.delete(p.n);
  }

  note(bytes) {
    const now = performance.now();
    this.log.push([now, bytes, this.requests.size]);
    while (this.log.length && this.log[0][0] < now - 12000) this.log.shift();
  }

  /** Megabits per second over the last moments when every lane was in use, or 0 without enough to go on. */
  speed() {
    const full = this.log.filter(([, , lanes]) => lanes >= LANES);
    let bytes = 0, time = 0;
    for (let i = 1; i < full.length; i++) {
      const gap = full[i][0] - full[i - 1][0];
      if (gap < 3000) { bytes += full[i][1]; time += gap; }
    }
    return time > 700 ? bytes * 8 / time / 1000 : 0;
  }

  stop() {
    this.stopped = true;
    this.eager = false;
    for (const r of this.requests) r.abort.abort();
    this.pieces.clear();
  }
}
