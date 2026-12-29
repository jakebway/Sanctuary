// Captions: loading, showing, finding them online by themselves, and the menu to choose, search, add, time and size them.
import { $, api, choices, make } from './common.js';

const video = $('video'), screen = $('captions');
const names = new Intl.DisplayNames([navigator.language, 'en'], { type: 'language' });
const common = ['en', 'es', 'fr', 'de', 'it', 'pt', 'nl', 'pl', 'ru', 'uk', 'ar', 'he', 'tr', 'hi', 'id', 'vi', 'th', 'zh', 'ja', 'ko', 'sv', 'no', 'da', 'fi', 'el', 'cs', 'hu', 'ro'];
const odd = { pob: 'pt-BR', zht: 'zh-Hant', zhe: 'zh', scc: 'sr', spl: 'es-419', ell: 'el', nob: 'no' }; // codes only OpenSubtitles uses
let track = null;      // one text track, refilled for each choice. Also what iPhones show in their own full screen.
let tell = () => {};    // shows a short message in the player
let item = null, list = [], chosen = null, shift = 0, cues = [], turn = 0;
let search = 0, searching = false; // the automatic search, which can be called off
let repaint = () => {}; // redraws the menu if it's open

const looks = () => ({ size: 1, box: false, ...choices.get('caption-look', {}) });

/** "eng", "en" and "en-US" are all "en". */
function plain(code) {
  if (!code || code === 'und') return '';
  try { return new Intl.Locale(odd[code] ?? code).language; } catch { return code; }
}
function languageName(code) {
  try { return names.of(odd[code] ?? code); } catch { return code; }
}
const preferred = () => choices.get('caption-language') || plain(navigator.language) || 'en';
const automatic = () => choices.get('caption-auto', false);
const autoSync = () => choices.get('caption-sync', true);
const titleOf = (m) => m.series ? `${m.name}, season ${m.season} episode ${m.episode}` : m.year ? `${m.name} (${m.year})` : m.name;

export function captionLabel(c) {
  const language = c.lang && c.lang !== 'und' ? languageName(c.lang) : '';
  if (c.source === 'added') return c.name;
  if (c.source === 'found') return language || c.name;
  return language && c.name && c.name.toLowerCase() !== language.toLowerCase() ? `${language} (${c.name})` : language || c.name || 'Captions';
}

export async function openCaptions(forItem, tellThem) {
  closeCaptions();
  item = forItem;
  tell = tellThem;
  style();
  const mine = ++turn;
  const [found] = await Promise.all([api(`/api/captions/${item.id}`).catch(() => []), choices.load()]);
  if (mine !== turn) return;
  style();
  list = found;
  // Same choice as last time for this video. Otherwise find some, if that's on.
  const before = choices.get(`caption-${item.id}`);
  if (before === 'off') return;
  const same = list.find((c) => c.key === before);
  // Timing used to be kept per video. It belongs to one captions file, and auto sync makes it unnecessary.
  const old = choices.get(`caption-shift-${item.id}`, 0);
  if (old && same) {
    choices.set(`caption-shift-${item.id}`, null);
    if (!same.synced?.sure) choices.set(shiftKey(same), old);
  }
  try {
    if (same) { await choose(same, false); await fit(same); }
    else if (automatic()) await findByItself();
  } catch (error) { if (item === forItem) tell(error.message); }
}

const shiftKey = (c) => `caption-shift-${item.id}-${c.key}`;

/** Uses captions the video already has in the preferred language, or attaches the best ones from online. */
async function findByItself() {
  const job = ++search;
  searching = true;
  repaint();
  try { await find(job); } finally { if (job === search) { searching = false; repaint(); } }
}
function stopSearch() { search++; searching = false; }

async function find(job) {
  const wanted = preferred(), language = languageName(wanted), mine = item;
  const here = list.find((c) => plain(c.lang) === wanted && !/forced|sign/i.test(c.name));
  if (here) { await choose(here, false); return fit(here); }
  tell(`Looking for ${language} captions...`);
  const found = await api(`/api/online/${mine.id}`);
  if (item !== mine || job !== search) return;
  if (!found.match) return tell("Couldn't tell which movie this is. Open captions, then Search online, to pick it.");
  const fitting = found.captions.filter((c) => plain(c.lang) === wanted);
  let first = null, worked = false;
  for (const c of fitting.slice(0, 4)) {
    if (job !== search) return;
    let kept;
    try { kept = await attach(c); } catch (error) { console.info('Trying the next captions:', error); continue; }
    if (item !== mine || job !== search) return;
    if (!worked) tell(`${language} captions added: ${titleOf(found.match)}`);
    worked = true;
    const timing = c.exact ? { sure: true } : await fit(kept, fitting.length > 1);
    if (item !== mine || job !== search || chosen?.key !== kept.key) return; // somebody picked something else meanwhile
    if (!timing || timing.sure) { if (first) await forget(first); return; }
    // These don't match the voices, so they're probably for another cut. See if the next ones do better.
    if (first) await forget(kept); else first = kept;
  }
  if (item !== mine) return;
  if (!worked) return tell(`No ${language} captions found for ${titleOf(found.match)}.`);
  if (first && chosen?.key !== first.key) await choose(first);
  tell("Couldn't match the captions to the voices, so the timing may be off. Captions, then Search online, has other versions.");
}

async function forget(c) {
  await api(`/api/captions/${item.id}/${c.key}`, { method: 'DELETE' }).catch(() => {});
  list = list.filter((x) => x.key !== c.key);
}

/** Auto sync: has the iPhone match captions to the voices. Returns what it found, or null if it wasn't needed or possible. */
async function fit(c, quiet = false) {
  if (!c || c.source === 'inside' || !autoSync()) return null;
  if (c.synced) return c.synced;
  const mine = item;
  tell('Matching the captions to the voices. This can take a minute.');
  // The list can be fetched again meanwhile, so mark whatever stands for these captions now.
  const mark = (what) => { for (const x of new Set([...list, chosen, c])) if (x?.key === c.key) Object.assign(x, what); };
  mark({ syncing: true, trouble: '' });
  repaint();
  let timing;
  try { timing = await api(`/api/sync/${mine.id}/${c.key}`, { method: 'POST' }); } catch (error) {
    if (item !== mine) return null;
    mark({ syncing: false, trouble: error.message });
    repaint();
    if (!quiet) tell(error.message);
    return null;
  }
  if (item !== mine) return timing;
  if (!autoSync()) { // switched off meanwhile
    mark({ syncing: false });
    await api(`/api/sync/${mine.id}/${c.key}`, { method: 'DELETE' }).catch(() => {});
    return null;
  }
  mark({ syncing: false, synced: timing });
  if (timing.sure) choices.set(shiftKey(c), null); // it replaces what was set by hand
  repaint();
  if (chosen?.key !== c.key) return timing;
  if (timing.sure) {
    shift = 0;
    await load(chosen);
    repaint();
    tell(Math.abs(timing.shift) < 0.3 && timing.scale === 1 ? 'The captions were already in sync.' : 'Captions synced to the voices.');
  } else if (!quiet) tell("These captions don't clearly match the voices. Another version may fit better.");
  return timing;
}

/** Saves captions from online with the video, and shows them. */
async function attach(c) {
  const mine = item;
  const { key } = await api(`/api/online/${mine.id}/${c.id}`, { method: 'POST' });
  const fresh = await api(`/api/captions/${mine.id}`);
  if (item !== mine) return;
  list = fresh;
  const kept = list.find((x) => x.key === key);
  await choose(kept);
  return kept;
}

export function closeCaptions() {
  turn++;
  stopSearch();
  clear();
  list = []; chosen = null; item = null;
}

function clear() {
  if (track) for (const cue of [...track.cues ?? []]) track.removeCue(cue);
  cues = [];
  screen.replaceChildren();
}

async function choose(c, remember = true) {
  const mine = ++turn;
  chosen = c;
  shift = c ? choices.get(shiftKey(c), 0) : 0;
  clear();
  if (remember) {
    choices.set(`caption-${item.id}`, c ? c.key : 'off');
  }
  if (c) await load(c, mine);
}

async function load(c, mine = ++turn) {
  const keep = item;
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
  const local = list.find((c) => plain(c.lang) === preferred()) ?? (automatic() ? null : list[0]);
  return local ? choose(local).then(() => { fit(local); }) : findByItself();
}

// ---- The menu. Each view fills the same panel. A late answer is dropped if the panel has moved on.

let view = 0;
const showing = (mine) => mine === view && $('cc').getAttribute('aria-expanded') === 'true';

function row(label, note, on, pick) {
  const b = make('button', 'choice', make('span', '', label, note ? make('small', '', note) : null));
  if (on !== null) { b.setAttribute('role', 'menuitemradio'); b.setAttribute('aria-checked', String(on)); }
  b.onclick = pick;
  return b;
}
function status() {
  const p = make('p', 'quiet');
  p.setAttribute('role', 'status');
  return p;
}
function languagePicker(codes, value, label, pick) {
  const select = make('select', '', ...codes.map(([code, text]) => { const o = make('option', '', text); o.value = code; return o; }));
  select.value = value;
  select.setAttribute('aria-label', label);
  select.onchange = () => pick(select.value);
  return select;
}

/** Fills the captions menu. changed() is called whenever something was picked. */
export function captionMenu(panel, changed) {
  const mine = ++view;
  const again = () => { changed(); if (showing(mine)) captionMenu(panel, changed); };
  repaint = () => { if (document.activeElement?.tagName !== 'SELECT') again(); };
  // Searching and syncing take a while, so the menu doesn't wait for them.
  const findNow = () => { findByItself().catch((error) => tell(error.message)); };
  const problem = status();
  const run = (doing, work) => async () => {
    problem.textContent = doing;
    try { await work(); again(); } catch (error) { problem.textContent = error.message; }
  };
  const language = preferred();
  const auto = row('Automatic captions', searching ? `Looking for ${languageName(language)} captions...` : `Finds ${languageName(language)} captions for every video`, null, () => {
    const on = !automatic();
    choices.set('caption-auto', on);
    if (on && !chosen) { choices.set(`caption-${item.id}`, null); findNow(); }
    if (!on) { stopSearch(); tell('Automatic captions are off.'); }
    again();
  });
  auto.setAttribute('role', 'switch');
  auto.setAttribute('aria-checked', String(automatic()));
  auto.classList.add('switch');
  const codes = [...new Set([language, plain(navigator.language), ...common])].filter(Boolean).map((c) => [c, languageName(c)]).sort((a, b) => a[1].localeCompare(b[1]));
  const picker = languagePicker(codes, language, 'Captions language', (code) => {
    choices.set('caption-language', code);
    if (automatic()) findNow();
    again();
  });
  const rows = [auto, make('div', 'setting', make('span', '', 'Language'), picker), make('h3', '', 'For this video'),
    row('Off', '', !chosen, run('', () => choose(null)))];
  const from = { inside: 'Built in', file: 'Next to the video', added: 'Added from a file' };
  for (const c of list) {
    const one = row(captionLabel(c), from[c.source] ?? `Found online: ${c.name}`, chosen?.key === c.key, run('Loading captions...', async () => { await choose(c); fit(c); }));
    if (c.source !== 'added' && c.source !== 'found') { rows.push(one); continue; }
    const remove = make('button', 'choice', 'Remove');
    remove.setAttribute('aria-label', `Remove ${captionLabel(c)}`);
    remove.onclick = run('', async () => {
      await api(`/api/captions/${item.id}/${c.key}`, { method: 'DELETE' });
      list = list.filter((x) => x !== c);
      if (chosen?.key === c.key) await choose(null);
    });
    rows.push(make('div', 'pair', one, remove));
  }
  $('caption-file').onchange = (event) => {
    const file = event.target.files[0];
    if (!file) return;
    run('Adding...', async () => {
      const { key } = await api(`/api/captions/${item.id}?name=${encodeURIComponent(file.name)}`, { body: file });
      list = await api(`/api/captions/${item.id}`);
      const kept = list.find((c) => c.key === key);
      await choose(kept);
      fit(kept);
    })();
    event.target.value = '';
  };
  rows.push(problem, row('Search online', 'Browse every version, in any language', null, () => browse(panel, changed)),
    row('Add a captions file', 'SRT, VTT or ASS, from this device', null, () => $('caption-file').click()));

  if (chosen) {
    const setting = (label, value, less, more, says) => {
      const minus = make('button', '', '−'), plus = make('button', '', '+');
      minus.setAttribute('aria-label', says[0]); plus.setAttribute('aria-label', says[1]);
      minus.onclick = () => { less(); again(); }; plus.onclick = () => { more(); again(); };
      return make('div', 'setting', make('span', '', label), minus, make('b', '', value), plus);
    };
    const look = looks();
    const resize = (by) => { choices.set('caption-look', { ...look, size: Math.min(2, Math.max(0.6, +(look.size + by).toFixed(1))) }); style(); };
    const move = (by) => { shift = +(shift + by).toFixed(2); choices.set(shiftKey(chosen), shift || null); fill(); };
    rows.push(make('h3', '', 'Look and timing'));
    if (chosen.source !== 'inside') {
      const s = chosen.synced, on = autoSync();
      const note = !on ? 'Matches captions to the voices' : chosen.syncing ? 'Listening for the voices...' : s?.sure ? 'Matched to the voices'
        : s ? "Couldn't match these. Try another version" : chosen.trouble || 'Matches captions to the voices';
      const sync = row('Auto sync', note, null, async () => {
        const c = chosen;
        choices.set('caption-sync', !on);
        if (!on) { fit(c); return again(); }
        c.synced = null;
        again();
        try { await api(`/api/sync/${item.id}/${c.key}`, { method: 'DELETE' }); if (chosen === c) await load(c); } catch (error) { tell(error.message); }
      });
      sync.setAttribute('role', 'switch');
      sync.setAttribute('aria-checked', String(on));
      sync.classList.add('switch');
      rows.push(sync);
    }
    rows.push(
      setting('Size', `${Math.round(look.size * 100)}%`, () => resize(-0.1), () => resize(0.1), ['Smaller captions', 'Bigger captions']),
      setting('Timing', shift ? `${shift > 0 ? '+' : ''}${shift.toFixed(1)} s` : 'On time', () => move(-0.5), () => move(0.5), ['Show captions sooner', 'Show captions later']),
      row('Dark background', '', look.box, () => { choices.set('caption-look', { ...look, box: !look.box }); style(); again(); }));
  }
  const top = panel.scrollTop, focus = [...panel.querySelectorAll('button')].indexOf(document.activeElement);
  panel.replaceChildren(...rows);
  panel.scrollTop = top;
  if (focus >= 0) panel.querySelectorAll('button')[focus]?.focus({ preventScroll: true });
}

function backRow(label, go) {
  const back = make('button', 'choice', `‹ ${label}`);
  back.onclick = go;
  return back;
}

/** Every version online for this video. */
async function browse(panel, changed) {
  const mine = ++view;
  const back = backRow('Captions', () => captionMenu(panel, changed)), problem = status();
  problem.textContent = 'Searching...';
  panel.replaceChildren(back, problem);
  back.focus();
  let found;
  try { found = await api(`/api/online/${item.id}`); } catch (error) { if (showing(mine)) problem.textContent = error.message; return; }
  if (!showing(mine)) return;
  if (!found.match) return pickTitle(panel, changed, found);

  const count = new Map();
  for (const c of found.captions) { const l = plain(c.lang) || c.lang; count.set(l, (count.get(l) ?? 0) + 1); }
  let language = count.has(preferred()) ? preferred() : '';
  const codes = [['', `All languages (${found.captions.length})`], ...[...count].map(([l, n]) => [l, `${languageName(l)} (${n})`]).sort((a, b) => a[1].localeCompare(b[1]))];
  const filter = make('input');
  filter.type = 'search';
  filter.placeholder = 'Filter, such as bluray or web';
  filter.setAttribute('aria-label', 'Filter by version');
  const results = make('div'), tried = new Set();
  const fillResults = () => {
    const terms = filter.value.toLowerCase().split(/\s+/).filter(Boolean);
    const some = found.captions.filter((c) => (!language || (plain(c.lang) || c.lang) === language) && terms.every((t) => c.release.toLowerCase().includes(t)));
    results.replaceChildren(...some.map((c) => {
      const note = [language ? '' : languageName(c.lang), c.exact ? 'Made for this exact file' : c.fps ? `${+c.fps.toFixed(2)} fps` : ''].filter(Boolean).join(', ');
      const on = tried.has(c.id) && chosen?.source === 'found' && c.id === last;
      const one = row(c.release || 'Unnamed version', note, on, async () => {
        problem.textContent = 'Adding...';
        try {
          const kept = await attach(c);
          if (!c.exact) fit(kept);
          last = c.id; tried.add(c.id);
          changed();
          problem.textContent = 'Added.';
          if (showing(mine)) { const top = panel.scrollTop; fillResults(); panel.scrollTop = top; }
        } catch (error) { problem.textContent = error.message; }
      });
      if (c.exact) one.classList.add('exact');
      return one;
    }));
    results.append(make('p', 'quiet', some.length ? 'From OpenSubtitles. Only the title and a fingerprint of the file are sent.' : ''));
    if (!some.length) results.append(make('p', 'quiet', found.captions.length ? 'Nothing fits. Try another language or a shorter filter.' : 'Nobody has shared captions for this one yet.'));
  };
  let last = null;
  filter.oninput = fillResults;
  const change = make('button', '', 'Change');
  change.onclick = () => pickTitle(panel, changed, found);
  const heading = make('div', 'setting', make('span', '', titleOf(found.match)), change);
  panel.replaceChildren(back, heading, make('div', 'finder', languagePicker(codes, language, 'Language', (l) => { language = l; fillResults(); }), filter), problem, results);
  problem.textContent = '';
  fillResults();
}

/** Asks which movie or episode this is. */
function pickTitle(panel, changed, found) {
  const mine = ++view;
  const back = backRow(found.match ? 'Results' : 'Captions', () => found.match ? browse(panel, changed) : captionMenu(panel, changed));
  const text = make('input'), go = make('button', 'primary', 'Search'), problem = status(), results = make('div');
  text.type = 'search';
  text.value = found.match?.name ?? found.suggestion ?? item.title;
  text.setAttribute('aria-label', 'Title');
  const use = async (m) => {
    problem.textContent = 'Saving...';
    try { await api(`/api/match/${item.id}`, { json: m }); if (showing(mine)) browse(panel, changed); } catch (error) { problem.textContent = error.message; }
  };
  const askEpisode = (m) => {
    const box = (label, value) => {
      const n = make('input');
      n.type = 'number'; n.min = 0; n.max = 9999; n.value = value; n.inputMode = 'numeric';
      return [make('label', '', label, n), n];
    };
    const [seasonBox, season] = box('Season', found.match?.season || found.season || 1);
    const [episodeBox, episode] = box('Episode', found.match?.episode || found.episode || 1);
    const done = make('button', 'primary', 'Find captions');
    done.onclick = () => use({ ...m, season: Math.trunc(+season.value) || 0, episode: Math.trunc(+episode.value) || 0 });
    results.replaceChildren(make('h3', '', `${m.name} (${m.year})`), make('div', 'finder', seasonBox, episodeBox, done));
    season.focus();
  };
  const search = async () => {
    if (!text.value.trim()) return;
    problem.textContent = 'Searching...';
    results.replaceChildren();
    try {
      const titles = await api(`/api/titles?name=${encodeURIComponent(text.value.trim())}`);
      if (!showing(mine)) return;
      problem.textContent = titles.length ? '' : 'Nothing found. Check the spelling, or try a shorter title.';
      results.replaceChildren(...titles.map((m) => row(m.name, [m.series ? 'Show' : 'Movie', m.year].filter(Boolean).join(', '), null, () => m.series ? askEpisode(m) : use(m))));
    } catch (error) { problem.textContent = error.message; }
  };
  go.onclick = search;
  text.onkeydown = (event) => { if (event.key === 'Enter') search(); };
  panel.replaceChildren(back, make('h3', '', 'Which movie or show is this?'), make('div', 'finder', text, go), problem, results);
  text.focus();
  search();
}
