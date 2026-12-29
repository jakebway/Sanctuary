// Small helpers shared by the library page and the player.
export const $ = (id) => document.getElementById(id);

export function make(tag, className, ...content) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  node.append(...content.filter((c) => c !== null && c !== undefined));
  return node;
}

/** Talks to the iPhone. onSignedOut is called when it wants the password again. */
export const session = { onSignedOut: () => {} };
export async function api(path, { method, json, body } = {}) {
  let response;
  try {
    response = await fetch(path, { method: method ?? (json || body ? 'POST' : 'GET'), body: json ? JSON.stringify(json) : body });
  } catch { throw new Error("Can't reach your iPhone. Check that Sanctuary is on."); }
  if (response.status === 401) { session.onSignedOut(); throw new Error('Please sign in again.'); }
  if (!response.ok) throw new Error((await response.text()).trim());
  return response.headers.get('Content-Type')?.includes('json') ? response.json() : null;
}

/** Settings remembered by this browser. */
export const saved = {
  get(key, otherwise) { try { return JSON.parse(localStorage.getItem(key)) ?? otherwise; } catch { return otherwise; } },
  set(key, value) { try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* private window */ } },
};

/** Caption choices. The iPhone keeps them, so they're the same on every device. This browser has a copy. */
let sending = Promise.resolve();
const send = (some) => { sending = sending.then(() => api('/api/choices', { json: some })).catch((error) => console.info('Not saved on the iPhone:', error)); };
export const choices = {
  get: saved.get,
  set(key, value) { saved.set(key, value); send({ [key]: value }); },
  async load() {
    await sending;
    const all = await api('/api/choices').catch(() => null);
    if (!all) return;
    const mine = {};
    try { for (const key of Object.keys(localStorage)) if (key.startsWith('caption-')) mine[key] = saved.get(key, null); } catch { /* private window */ }
    // The first device brings its choices along. After that, the iPhone's count.
    if (!Object.keys(all).length) { if (Object.keys(mine).length) send(mine); return; }
    for (const key of Object.keys(mine)) if (!(key in all)) localStorage.removeItem(key);
    for (const [key, value] of Object.entries(all)) saved.set(key, value);
  },
};

export const size = (bytes) => bytes > 1e9 ? `${(bytes / 1e9).toFixed(1)} GB` : `${Math.max(1, Math.round(bytes / 1e6))} MB`;
export function spoken(seconds) {
  const h = Math.floor(seconds / 3600), m = Math.round(seconds % 3600 / 60);
  return h ? `${h} hr ${m} min` : `${Math.max(1, m)} min`;
}
export function clock(seconds) {
  const s = Math.max(0, Math.floor(seconds || 0)), h = Math.floor(s / 3600), pad = (n) => String(n).padStart(2, '0');
  return h ? `${h}:${pad(Math.floor(s % 3600 / 60))}:${pad(s % 60)}` : `${Math.floor(s / 60)}:${pad(s % 60)}`;
}
