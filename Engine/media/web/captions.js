// Captions: loading, showing, and the menu to choose, add, time and size them.
import { $, api, make, saved } from './common.js';

const video = $('video'), screen = $('captions');
const languages = new Intl.DisplayNames([navigator.language, 'en'], { type: 'language' });
let track = null;      // one text track, refilled for each choice. Also what iPhones show in their own full screen.
let item = null, list = [], chosen = null, shift = 0, cues = [], turn = 0;

const looks = () => ({ size: 1, box: false, ...saved.get('caption-look', {}) });

export function captionLabel(c) {
  let language = '';
  if (c.lang && c.lang !== 'und') { try { language = languages.of(c.lang); } catch { language = c.lang; } }
  if (c.source === 'added') return c.name;
  return language && c.name && c.name.toLowerCase() !== language.toLowerCase() ? `${language} (${c.name})` : language || c.name || 'Captions';
}

export async function openCaptions(forItem) {
  closeCaptions();
  item = forItem;
  style();
  const mine = ++turn;
  const found = await api(`/api/captions/${item.id}`).catch(() => []);
  if (mine !== turn) return;
  list = found;
  shift = saved.get(`caption-shift-${item.id}`, 0);
  // Same choice as last time for this video, or else the language used last anywhere.
  const before = saved.get(`caption-${item.id}`), language = saved.get('caption-language');
  const pick = before === 'off' ? null : list.find((c) => c.key === before) ?? (language ? list.find((c) => c.lang.slice(0, 2) === language) : null);
  if (pick) await choose(pick, false);
}

export function closeCaptions() {
  turn++;
  clear();
  list = []; chosen = null; item = null;
}

function clear() {
  if (track) for (const cue of [...track.cues ?? []]) track.removeCue(cue);
  cues = [];
  screen.replaceChildren();
}

async function choose(c, remember = true) {
  const mine = ++turn, keep = item;
  chosen = c;
  clear();
  if (remember) {
    saved.set(`caption-${item.id}`, c ? c.key : 'off');
    saved.set('caption-language', c?.lang ? c.lang.slice(0, 2) : null);
  }
  if (!c) return;
  const response = await fetch(`/captions/${item.id}/${c.key}`);
  if (mine !== turn || item !== keep) return;
  if (!response.ok) { chosen = null; throw new Error((await response.text()).trim()); }
  const text = await response.text();
  if (mine !== turn) return;
  cues = [...text.matchAll(/^(\d+):(\d+):([\d.]+) --> (\d+):(\d+):([\d.]+)\n((?:.+\n?)+)/gm)].map((m) => ({
    start: m[1] * 3600 + m[2] * 60 + +m[3], end: m[4] * 3600 + m[5] * 60 + +m[6], text: m[7].trim(),
  }));
  fill();
}

function fill() {
  if (!track) {
    track = video.addTextTrack('captions', 'Captions', 'en');
    track.addEventListener('cuechange', paint);
  }
  for (const cue of [...track.cues ?? []]) track.removeCue(cue);
  track.mode = nativeFull ? 'showing' : 'hidden';
  for (const c of cues) if (c.end + shift > 0) track.addCue(new VTTCue(Math.max(0, c.start + shift), c.end + shift, c.text));
  paint();
}

function paint() {
  const now = [...track?.activeCues ?? []].map((cue) => make('div', '', make('span', '', cue.getCueAsHTML())));
  screen.replaceChildren(...now);
}

// iPhones play full screen in Apple's own player, which draws the track itself.
let nativeFull = false;
for (const [event, on] of [['webkitbeginfullscreen', true], ['webkitendfullscreen', false]]) {
  video.addEventListener(event, () => { nativeFull = on; if (track) track.mode = on ? 'showing' : 'hidden'; });
}

function style() {
  const look = looks();
  screen.style.setProperty('--caption-size', look.size);
  screen.classList.toggle('box', look.box);
}

export const captionsOn = () => !!chosen;

/** C on the keyboard. */
export function toggleCaptions() {
  if (chosen) return choose(null);
  const last = list.find((c) => c.lang.slice(0, 2) === saved.get('caption-language')) ?? list[0];
  return last ? choose(last) : Promise.resolve();
}

/** Fills the captions menu. changed() is called whenever something was picked. */
export function captionMenu(panel, changed) {
  const again = () => { captionMenu(panel, changed); changed(); };
  const problem = make('p', 'quiet');
  problem.setAttribute('role', 'status');
  const choice = (label, note, on, pick) => {
    const b = make('button', 'choice', make('span', '', label, note ? make('small', '', note) : null));
    b.setAttribute('role', 'menuitemradio');
    b.setAttribute('aria-checked', String(on));
    b.onclick = async () => {
      problem.textContent = 'Loading captions...';
      try { await pick(); again(); } catch (error) { problem.textContent = error.message; }
    };
    return b;
  };
  const rows = [make('h3', '', 'Captions'), choice('Off', '', !chosen, () => choose(null))];
  for (const c of list) {
    const row = choice(captionLabel(c), { inside: 'Built in', file: 'Next to the video', added: 'Added here' }[c.source], chosen?.key === c.key, () => choose(c));
    if (c.source !== 'added') { rows.push(row); continue; }
    const remove = make('button', 'choice', 'Remove');
    remove.style.width = 'auto';
    remove.onclick = async () => {
      try {
        await api(`/api/captions/${item.id}/${c.key}`, { method: 'DELETE' });
        list = list.filter((x) => x !== c);
        if (chosen?.key === c.key) await choose(null);
        again();
      } catch (error) { problem.textContent = error.message; }
    };
    rows.push(make('div', 'pair', row, remove));
  }
  const add = make('button', 'choice', make('span', '', 'Add a captions file', make('small', '', 'SRT, VTT or ASS, from this device')));
  add.onclick = () => $('caption-file').click();
  $('caption-file').onchange = async (event) => {
    const file = event.target.files[0];
    event.target.value = '';
    if (!file) return;
    problem.textContent = 'Adding...';
    try {
      const { key } = await api(`/api/captions/${item.id}?name=${encodeURIComponent(file.name)}`, { body: file });
      list = await api(`/api/captions/${item.id}`);
      await choose(list.find((c) => c.key === key));
      again();
    } catch (error) { problem.textContent = error.message; }
  };
  rows.push(add, problem);

  if (chosen) {
    const setting = (label, value, less, more, names) => {
      const minus = make('button', '', '−'), plus = make('button', '', '+');
      minus.setAttribute('aria-label', names[0]); plus.setAttribute('aria-label', names[1]);
      minus.onclick = () => { less(); again(); }; plus.onclick = () => { more(); again(); };
      return make('div', 'setting', make('span', '', label), minus, make('b', '', value), plus);
    };
    const look = looks();
    const resize = (by) => { saved.set('caption-look', { ...look, size: Math.min(2, Math.max(0.6, +(look.size + by).toFixed(1))) }); style(); };
    const move = (by) => { shift = +(shift + by).toFixed(2); saved.set(`caption-shift-${item.id}`, shift); fill(); };
    rows.push(make('h3', '', 'Look and timing'),
      setting('Size', `${Math.round(look.size * 100)}%`, () => resize(-0.1), () => resize(0.1), ['Smaller captions', 'Bigger captions']),
      setting('Timing', shift ? `${shift > 0 ? '+' : ''}${shift.toFixed(1)} s` : 'On time', () => move(-0.5), () => move(0.5), ['Show captions sooner', 'Show captions later']),
      choice('Dark background', '', look.box, async () => { saved.set('caption-look', { ...look, box: !look.box }); style(); }));
  }
  panel.replaceChildren(...rows);
}
