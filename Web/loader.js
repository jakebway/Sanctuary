// Downloads a file in pieces over several connections at once. A phone's upload loses packets now and then, and each
// loss slows down only the connection it hits, so five together are several times faster than one (see docs/speed.md).
//
// It also collects as much of what's coming up as the connection allows, so the video keeps playing when the phone loses
// its signal for a while. That goes on the shelf: blobs, which browsers move to disk by themselves when there's a lot.

const PIECE = 64 * 1024;
const RUN = 8;         // pieces per request when fetching ahead. Each is handed over as soon as it has arrived.
const LANES = 5;       // browsers allow six connections per site. The sixth is for pieces needed right now.
const AHEAD = 144;     // pieces to fetch before they're asked for, until it's clear that somebody is watching (9 MB)
const SHELF = Math.round((matchMedia('(pointer: coarse)').matches ? 500e6 : 2e9) / PIECE); // pieces to hold in all
const SILENCE = 15000; // milliseconds without any data after which a connection must be dead
const HEADS = 2;       // places to read from at once: picture and sound
const KEEP = 160;      // of those, how many small ones to keep in memory (10 MB)

export class Loader {
  constructor(url) {
    this.url = url;
    this.pieces = new Map();  // number -> { promise, data or blob and place in it, waiting, used }
    this.requests = new Set();
    this.length = null;
    this.heads = [];          // places being read from: { start, at, next, first }. Newest last.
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
    if (this.eager) { this.follow(first, last); this.fill(); }
    const parts = await waiting;
    const out = new Uint8Array(to - from);
    parts.forEach((part, i) => {
      const start = (first + i) * PIECE;
      const a = Math.max(from, start), b = Math.min(to, start + part.length);
      out.set(part.subarray(a - start, b - start), a - from);
    });
    return out;
  }

  /**
   * Keeps track of who reads where. Some films store the sound far away from the picture, so there can be two readers.
   * Following only one would throw away the other's head start each time they take turns.
   */
  follow(first, last) {
    let head = this.heads.find((h) => first >= h.at - AHEAD && first <= h.next + 8);
    if (!head) {
      head = { start: first, at: last, next: last + 1, first: this.heads.length ? 4 : 5 * RUN };
      this.heads.push(head);
      if (this.heads.length > HEADS) { this.heads.shift(); this.dropStrays(); }
    } else { // most recently used goes last
      this.heads.splice(this.heads.indexOf(head), 1);
      this.heads.push(head);
    }
    head.at = Math.max(head.at, last);
    head.next = Math.max(head.next, last + 1);
  }

  /** Somebody jumped to another moment: forget where was being read. */
  jump() {
    this.heads = [];
    this.dropStrays();
  }

  /** Calls off downloads that nobody waits for and no reader is heading to. */
  dropStrays() {
    for (const r of this.requests) {
      const n = r.pieces[0].n;
      if (!r.pieces.some((p) => p.waiting) && !this.heads.some((h) => n >= h.start && n < h.next)) r.abort.abort();
    }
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
    try { return await Promise.all(all.map((p) => p.blob ? this.unshelve(p) : p.promise)); } finally { for (const p of all) p.waiting--; }
  }

  /** Moves what just arrived together out of memory. */
  shelve(pieces) {
    const blob = new Blob(pieces.map((p) => p.data));
    let place = 0;
    for (const p of pieces) {
      Object.assign(p, { blob, place, size: p.data.length });
      place += p.size;
      p.data = p.promise = p.done = p.fail = null;
    }
  }

  async unshelve(p) {
    try { return new Uint8Array(await p.blob.slice(p.place, p.place + p.size).arrayBuffer()); } catch (error) {
      console.info('Fetching it again:', error); // the browser ran out of room and dropped it
      if (this.pieces.get(p.n) === p) this.pieces.delete(p.n);
      return (await this.want(p.n, p.n))[0];
    }
  }

  /** How far ahead to fetch for a reader. */
  goal(head) {
    const read = (h) => h.at - h.start;
    const most = this.heads.reduce((a, b) => (read(b) > read(a) ? b : a));
    // The one that reads most is the picture. It gets most of the shelf, the rest is for rewinding.
    if (head === most) return head.at + (read(head) > AHEAD / 2 ? Math.floor(SHELF * 0.8) : Math.min(AHEAD, head.first + 2 * read(head)));
    // The sound gets as many minutes as the picture, in far fewer pieces.
    const minutes = (most.next - most.at) / Math.max(1, read(most));
    return head.at + head.first + Math.ceil(read(head) * Math.max(2, minutes * 1.1));
  }

  add(n) {
    const p = { n, data: null, waiting: 0, used: performance.now() };
    p.promise = new Promise((done, fail) => { p.done = done; p.fail = fail; });
    p.promise.catch(() => {}); // a head start nobody ends up needing may fail quietly
    this.pieces.set(n, p);
    return p;
  }

  fill() {
    const end = Math.floor((this.length - 1) / PIECE);
    while (!this.stopped && this.requests.size < LANES) {
      let best = null, least = Infinity;
      for (const h of this.heads) {
        const goal = Math.min(end, this.goal(h));
        while (h.next <= goal && this.pieces.has(h.next)) h.next++;
        const share = (h.next - h.at) / Math.max(1, goal - h.at);
        if (h.next <= goal && share < least) { best = { h, goal }; least = share; }
      }
      if (!best) return;
      const { h, goal } = best, run = [];
      while (run.length < RUN && h.next <= goal && !this.pieces.has(h.next)) run.push(this.add(h.next++));
      this.request(run);
    }
  }

  async request(pieces) {
    const r = { pieces, abort: new AbortController() };
    this.requests.add(r);
    try {
      for (let attempt = 0; pieces.some((p) => !p.data); attempt++) {
        try { await this.fetch(r, pieces.filter((p) => !p.data)); } catch (error) {
          if (r.abort.signal.aborted || error.final) throw error;
          // The phone may be changing networks, or have no signal. Keep at it: there may be minutes of video left to watch.
          await new Promise((go) => {
            const timer = setTimeout(go, Math.min(4000, 300 * 2 ** attempt));
            r.abort.signal.addEventListener('abort', () => { clearTimeout(timer); go(); }, { once: true });
          });
          if (r.abort.signal.aborted) throw error;
        }
      }
    } catch (error) {
      for (const p of pieces) if (!p.data) { this.pieces.delete(p.n); p.fail(error); }
    }
    this.requests.delete(r);
    if (pieces.length > 1 && !this.stopped && pieces.every((p) => p.data)) this.shelve(pieces);
    this.forget();
    if (this.eager) this.fill();
  }

  async fetch(r, pieces) {
    const from = pieces[0].n * PIECE, to = (pieces.at(-1).n + 1) * PIECE;
    const dead = new AbortController(), quit = () => dead.abort();
    let timer = setTimeout(quit, SILENCE);
    r.abort.signal.addEventListener('abort', quit, { once: true });
    try { await this.receive(pieces, from, to, dead.signal, () => { clearTimeout(timer); timer = setTimeout(quit, SILENCE); }); } finally {
      clearTimeout(timer);
      r.abort.signal.removeEventListener('abort', quit);
    }
  }

  async receive(pieces, from, to, signal, alive) {
    const answer = await fetch(this.url, { headers: { Range: `bytes=${from}-${to - 1}` }, signal, cache: 'no-store' });
    if (answer.status !== 206) {
      answer.body?.cancel();
      throw Object.assign(new Error(answer.status === 401 ? 'Please sign in again.' : `The iPhone answered ${answer.status}.`), { final: answer.status < 500 });
    }
    const length = Number(answer.headers.get('Content-Range').split('/')[1]);
    this.length ??= length;
    if (length !== this.length) { // the lighter version took its place
      answer.body?.cancel();
      throw Object.assign(new Error("Your iPhone changed this video. Close it and open it again."), { final: true });
    }
    const reader = answer.body.getReader();
    let i = 0, part = null, at = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      alive();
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
    const oldest = (from, most) => {
      from.sort((a, b) => a.used - b.used);
      for (const p of from.slice(0, Math.max(0, from.length - most))) this.pieces.delete(p.n);
    };
    const loose = [...this.pieces.values()].filter((p) => p.data && !p.waiting);
    if (loose.length > KEEP) oldest(loose, KEEP);
    const extra = this.pieces.size - SHELF;
    if (extra <= 0) return;
    // Never what somebody is heading to. Clear some more while at it, so this isn't needed every time.
    const past = [...this.pieces.values()].filter((p) => p.blob && !p.waiting && !this.heads.some((h) => p.n >= h.at - AHEAD && p.n < h.next));
    oldest(past, past.length - extra - 400);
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

  /** Megabits per second in the last five seconds, whatever was asked for. */
  arriving() {
    const since = performance.now() - 5000;
    let bytes = 0;
    for (const [time, size] of this.log) if (time > since) bytes += size;
    return bytes * 8 / 5e6;
  }

  /** Bytes that are here and follow on from what the busiest reader has read. */
  ready() {
    const head = this.heads.reduce((a, b) => (!a || b.at - b.start > a.at - a.start ? b : a), null);
    if (!head) return 0;
    let n = head.at + 1;
    while (n < head.next && (this.pieces.get(n)?.blob || this.pieces.get(n)?.data)) n++;
    return (n - 1 - head.at) * PIECE;
  }

  stop() {
    this.stopped = true;
    this.eager = false;
    for (const r of this.requests) r.abort.abort();
    this.pieces.clear();
  }
}
