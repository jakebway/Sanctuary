// The library page: sign-in, shelves, details, renaming and music. theater.js plays videos.
import { $, api, make, saved, session, size, spoken } from './common.js';
import { icon } from './icons.js';
import { openTheater, theaterOpen } from './theater.js';

const audio = $('audio');
let items = [], positions = {}, songs = [], song = null;

function show(which) {
  $('login').hidden = which !== 'login';
  $('home').hidden = which !== 'home';
  if (which === 'login') {
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    $('password').focus();
  }
}
session.onSignedOut = () => show('login');

function notice(text) { $('notice').textContent = text; $('notice').hidden = !text; }

async function refresh() {
  ({ items, positions } = await api('/api/library'));
  notice('');
  show('home');
  draw();
  introduce();
  setTimeout(() => import('./player/player.js'), 400); // so that pressing Play doesn't have to wait for it
}

/** Tells the iPhone whether this browser can play lighter versions, so it knows if originals can go. */
const media = window.ManagedMediaSource ?? window.MediaSource;
const playsLighter = ['hvc1.1.6.L120.B0', 'hvc1.1.6.L150.B0'].every((c) => media?.isTypeSupported(`video/mp4; codecs="${c}"`));
let introduced = false;
function introduce() {
  if (introduced) return;
  introduced = true;
  const id = saved.get('browser', null) ?? Array.from(crypto.getRandomValues(new Uint8Array(12)), (n) => n.toString(16).padStart(2, '0')).join('');
  saved.set('browser', id);
  api('/api/player', { json: { id, lighter: playsLighter } }).catch(() => { introduced = false; });
}

// ---- Shelves

const lately = (a, b) => b.added - a.added;

function draw() {
  const find = $('search').value.trim().toLowerCase();
  const match = items.filter((i) => !find || `${i.title} ${i.file}`.toLowerCase().includes(find));
  const videos = match.filter((i) => i.kind === 'video');
  songs = match.filter((i) => i.kind === 'music');
  const started = videos.filter((i) => positions[i.id]).sort((a, b) => positions[b.id].when - positions[a.id].when);
  const shelves = $('shelves');
  shelves.replaceChildren();
  drawHero(find ? null : started[0] ?? [...videos].sort(lately)[0]);

  const shelf = (title, list, build, className) => {
    if (list.length) shelves.append(make('h2', '', title), make('div', className, ...list.map(build)));
  };
  if (!find) {
    shelf('Keep watching', started, tile, 'strip');
    if (videos.length > 8) shelf('Just added', [...videos].sort(lately).slice(0, 12), tile, 'strip');
  }
  for (const folder of [...new Set(videos.map((i) => i.folder))].sort()) {
    shelf(folder.split('/').pop() || 'Videos', videos.filter((i) => i.folder === folder), tile, 'grid');
  }
  shelf('Music', songs, songRow, 'songs');

  if (!match.length) {
    shelves.append(make('h2', '', find ? 'Nothing found' : 'Nothing here yet'),
      make('p', 'quiet', find ? 'Try a different word.' : 'Open Sanctuary on your iPhone and tap Media. What you add shows up here right away.'));
  }
}

function colours(item) {
  let hue = 0;
  for (const c of item.file) hue = (hue * 31 + c.codePointAt(0)) % 360;
  return `linear-gradient(140deg, hsl(${hue} 42% 32%), hsl(${(hue + 50) % 360} 48% 11%))`;
}

function drawHero(item) {
  const hero = $('hero');
  hero.hidden = !item;
  if (!item) return;
  hero.style.background = '';
  hero.style.backgroundImage = item.art ? `url(/art/${item.id})` : colours(item);
  const left = positions[item.id];
  const play = make('button', 'primary', icon('play'), left ? 'Resume' : 'Play');
  play.onclick = () => watch(item);
  const more = make('button', '', 'Details');
  more.onclick = () => openDetails(item);
  hero.replaceChildren(make('div', '', make('h2', '', item.title),
    make('p', 'quiet', left ? `${spoken(left.duration - left.at)} left` : describe(item)), make('div', 'row', play, more)));
}

const current = (item) => size(item.small || item.size);
const describe = (item) => `${item.ext.toUpperCase()}, ${current(item)}`;

function cover(item) {
  const box = make('div', 'cover');
  if (item.art) {
    const image = make('img');
    image.src = `/art/${item.id}`; image.alt = ''; image.loading = 'lazy';
    box.append(image);
  } else {
    box.style.background = colours(item);
    box.append(make('span', 'letter', [...item.title][0].toUpperCase()));
  }
  const p = positions[item.id];
  if (p?.duration) {
    const bar = make('i');
    bar.style.width = `${Math.min(100, p.at / p.duration * 100)}%`;
    box.append(make('div', 'done', bar));
  }
  return box;
}

function tile(item) {
  const p = positions[item.id];
  const button = make('button', 'tile', cover(item), make('div', 'name', item.title),
    make('div', 'info', p?.duration ? `${spoken(p.duration - p.at)} left` : describe(item)));
  button.onclick = () => openDetails(item);
  return button;
}

// ---- Details and renaming

async function openDetails(item) {
  const box = $('details'), left = positions[item.id];
  const picture = make('div', 'backdrop');
  picture.style.backgroundImage = item.art ? `url(/art/${item.id})` : colours(item);
  const title = make('h2', '', item.title);
  title.id = 'details-title';
  const play = make('button', 'primary', icon('play'), left ? `Resume, ${spoken(left.duration - left.at)} left` : 'Play');
  play.onclick = () => { box.close(); watch(item); };
  const again = left && make('button', '', 'Start over');
  if (again) again.onclick = () => { box.close(); delete positions[item.id]; watch(item); };
  const about = make('dd', '', `${item.file.split('/').pop()}, ${current(item)}`);
  if (item.lightened) about.append(make('span', 'tag', 'Lightened'));
  const facts = make('dl', '', make('dt', '', 'File'), about);
  const captions = make('dd', '', 'Checking...');
  facts.append(make('dt', '', 'Captions'), captions);
  const rename = make('button', '', 'Rename');
  rename.onclick = async () => { if (await askName(item)) openDetails(items.find((i) => i.id === item.id) ?? item); };
  const download = make('a', 'button', 'Download');
  download.href = `/media/${item.id}?download${item.small ? '&v=small' : ''}`;
  const close = make('button', '', 'Close');
  close.onclick = () => box.close();
  box.replaceChildren(picture, make('div', 'body', title, make('div', 'row', play, again), facts, make('div', 'row', rename, download, close),
    item.small && !playsLighter ? make('p', 'quiet', "This browser can't play lightened videos, so your iPhone keeps the original too. Chrome or Edge might.") : ''));
  if (!box.open) box.showModal();
  play.focus();
  const list = await api(`/api/captions/${item.id}`).catch(() => []);
  captions.textContent = list.length ? `${list.length} available` : 'None yet. The player can find some online.';
}

function askName(item) {
  const box = $('rename'), text = $('rename-text');
  text.value = item.title;
  box.returnValue = '';
  box.showModal();
  text.select();
  return new Promise((done) => {
    box.onclose = async () => {
      if (box.returnValue !== 'save' || text.value.trim() === item.title) return done(false);
      try {
        await api(`/api/rename/${item.id}`, { json: { title: text.value } });
        await refresh();
        if (song?.id === item.id) $('music-title').textContent = items.find((i) => i.id === item.id)?.title ?? '';
        done(true);
      } catch (error) { notice(error.message); done(false); }
    };
  });
}
for (const box of document.querySelectorAll('dialog')) {
  box.addEventListener('click', (event) => { if (event.target === box) box.close(); }); // tapping outside closes it
}

function watch(item) {
  audio.pause();
  openTheater(item, positions, () => refresh().catch((error) => notice(error.message)));
}

// ---- Music

function songRow(item) {
  const title = make('button', 'title', item.title);
  title.onclick = () => playSong(item);
  const more = make('button', 'icon', icon('more'));
  more.setAttribute('aria-label', `Rename ${item.title}`);
  more.onclick = () => askName(item);
  const row = make('div', 'song', title, more);
  row.dataset.id = item.id;
  row.dataset.on = song?.id === item.id;
  return row;
}

function playSong(item) {
  song = item;
  $('music').hidden = false;
  $('music-title').textContent = item.title;
  audio.src = `/media/${item.id}`;
  audio.play().catch(() => {});
  document.querySelectorAll('.song').forEach((row) => { row.dataset.on = row.dataset.id === item.id; });
  if ('mediaSession' in navigator) {
    navigator.mediaSession.metadata = new MediaMetadata({ title: item.title, artist: 'Sanctuary' });
    navigator.mediaSession.setActionHandler('nexttrack', () => skip(1));
    navigator.mediaSession.setActionHandler('previoustrack', () => skip(-1));
  }
}
function skip(step) {
  const next = songs[songs.findIndex((s) => s.id === song?.id) + step];
  if (next) playSong(next);
}
audio.addEventListener('ended', () => skip(1));
audio.addEventListener('error', () => { if (audio.src) $('music-title').textContent = "This browser can't play that song."; });

// ---- Signing in and out

$('search').oninput = draw;
$('logout').onclick = async () => {
  await api('/api/logout', { method: 'POST' }).catch(() => {});
  audio.pause();
  $('music').hidden = true;
  show('login');
};
$('login').querySelector('form').onsubmit = async (event) => {
  event.preventDefault();
  $('login-message').textContent = '';
  try {
    await api('/api/login', { json: { password: $('password').value } });
    $('password').value = '';
    await refresh();
  } catch (error) { $('login-message').textContent = error.message; }
};
document.addEventListener('visibilitychange', () => {
  const free = !document.hidden && !$('home').hidden && !theaterOpen() && !document.querySelector('dialog[open]');
  if (free) refresh().catch((error) => notice(error.message));
});
refresh().catch((error) => { if ($('login').hidden) { show('home'); notice(error.message); } });
