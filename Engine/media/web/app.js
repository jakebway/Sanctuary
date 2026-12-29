// The website: sign-in, the shelves, and the players. player/player.js handles the awkward video files.
const $ = (id) => document.getElementById(id);
const video = $('video'), audio = $('audio');
let items = [], positions = {}, songs = [], playing = null, helper = null, openCount = 0;

async function api(path, body) {
  const options = body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
  let response;
  try { response = await fetch(path, options); } catch { throw new Error("Can't reach your iPhone. Check that Sanctuary is on."); }
  if (response.status === 401) { show('login'); throw new Error('Please sign in again.'); }
  if (!response.ok) throw new Error((await response.text()).trim());
  return response.status === 204 ? null : response.json();
}

function show(which) {
  $('login').hidden = which !== 'login';
  $('home').hidden = which !== 'home';
  if (which === 'login') { closeVideo(); $('password').focus(); }
}

function notice(text) { $('notice').textContent = text; $('notice').hidden = !text; }

function make(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

const size = (bytes) => bytes > 1e9 ? `${(bytes / 1e9).toFixed(1)} GB` : `${Math.max(1, Math.round(bytes / 1e6))} MB`;
const clock = (s) => { s = Math.round(s); const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60); return h ? `${h} hr ${m} min` : `${Math.max(1, m)} min`; };

// ---- Shelves

async function refresh() {
  ({ items, positions } = await api('/api/library'));
  show('home');
  draw();
}

function draw() {
  const find = $('search').value.trim().toLowerCase();
  const match = items.filter((i) => !find || `${i.title} ${i.folder}`.toLowerCase().includes(find));
  const videos = match.filter((i) => i.kind === 'video');
  songs = match.filter((i) => i.kind === 'music');
  const shelves = $('shelves');
  shelves.replaceChildren();

  const shelf = (title, list, build, className) => {
    if (!list.length) return;
    const box = make('div', className);
    box.append(...list.map(build));
    shelves.append(make('h2', '', title), box);
  };
  shelf('Keep watching', videos.filter((i) => positions[i.id]).sort((a, b) => positions[b.id].when - positions[a.id].when), tile, 'grid');
  const folders = [...new Set(videos.map((i) => i.folder))].sort();
  for (const folder of folders) shelf(folder || 'Videos', videos.filter((i) => i.folder === folder), tile, 'grid');
  shelf('Music', songs, song);

  if (!match.length) {
    shelves.append(make('h2', '', find ? 'Nothing found' : 'Nothing here yet'),
      make('p', 'quiet', find ? 'Try a different word.' : 'Open Sanctuary on your iPhone and tap Add movies or music. Then reload this page.'));
  }
}

function tile(item) {
  const button = make('button', 'tile');
  const cover = make('div', 'cover');
  if (item.art) {
    const image = make('img');
    image.src = `/art/${item.id}`; image.alt = ''; image.loading = 'lazy';
    cover.append(image);
  } else {
    let hue = 0;
    for (const c of item.title) hue = (hue * 31 + c.codePointAt(0)) % 360;
    cover.style.background = `linear-gradient(140deg, hsl(${hue} 45% 34%), hsl(${(hue + 50) % 360} 50% 14%))`;
    cover.append(make('span', 'letter', [...item.title][0].toUpperCase()));
  }
  const p = positions[item.id];
  if (p?.duration) {
    const done = make('div', 'done');
    done.style.width = `${Math.min(100, p.at / p.duration * 100)}%`;
    cover.append(done);
  }
  button.append(cover, make('div', 'name', item.title),
    make('div', 'info', p?.duration ? `${clock(p.duration - p.at)} left` : size(item.size)));
  button.onclick = () => openVideo(item);
  return button;
}

function song(item) {
  const button = make('button', 'song');
  button.dataset.id = item.id;
  button.append(make('span', '', item.title), make('span', 'info', item.folder || size(item.size)));
  button.setAttribute('aria-current', String(playing?.id === item.id));
  button.onclick = () => playSong(item);
  return button;
}

// ---- Video

async function openVideo(item) {
  closeVideo();
  audio.pause();
  const mine = ++openCount;
  const url = `/media/${item.id}`, say = (text) => { if (mine === openCount) $('theater-message').textContent = text; };
  playing = item;
  $('now-title').textContent = item.title;
  $('download').href = `${url}?download`;
  $('theater').hidden = false;
  document.body.style.overflow = 'hidden';
  $('close').focus();
  if (item.subs) {
    const track = make('track');
    track.kind = 'subtitles'; track.label = 'Subtitles'; track.srclang = 'en'; track.src = `/subs/${item.id}`;
    video.append(track);
  }
  const from = positions[item.id]?.at ?? 0;

  const repackage = async (at) => {
    say('Getting this video ready...');
    try {
      const player = await import('./player/player.js');
      const result = await player.play(video, url, at);
      if (mine !== openCount) return result.stop();
      helper = result;
      say(result.silent ? "This browser can't play this video's sound." : '');
      video.play().catch(() => {});
    } catch (error) {
      if (mine !== openCount) return;
      console.error(error);
      const known = /can't|too old|no video/i.test(error.message);
      say(`${known ? error.message : "This video wouldn't play in this browser."} You can still download it.`);
    }
  };

  if (['mp4', 'm4v', 'mov', 'webm'].includes(item.ext)) {
    video.onerror = () => { video.onerror = null; repackage(from); };
    video.src = url;
    if (from) video.currentTime = from;
    video.play().catch(() => {});
    if (item.ext !== 'webm') {
      const player = await import('./player/player.js');
      const works = await player.soundWorks(url, video).catch(() => true);
      if (!works && mine === openCount && video.onerror) { video.onerror = null; repackage(video.currentTime || from); }
    }
  } else {
    repackage(from);
  }
}

function closeVideo() {
  if ($('theater').hidden) return;
  savePosition();
  openCount++;
  helper?.stop();
  helper = null;
  video.onerror = null;
  video.pause();
  video.removeAttribute('src');
  video.replaceChildren();
  video.load();
  $('theater').hidden = true;
  $('theater-message').textContent = '';
  document.body.style.overflow = '';
  playing = null;
  draw();
}

function savePosition() {
  if (!playing || playing.kind !== 'video' || !Number.isFinite(video.duration) || !video.currentTime) return;
  const at = video.currentTime, duration = video.duration;
  if (at < 10 || at > duration * 0.95) delete positions[playing.id];
  else positions[playing.id] = { at, duration, when: Date.now() / 1000 };
  fetch(`/api/position/${playing.id}`, { method: 'POST', body: JSON.stringify({ at, duration }), keepalive: true }).catch(() => {});
}

setInterval(() => { if (!video.paused) savePosition(); }, 15000);
video.addEventListener('pause', savePosition);
video.addEventListener('sanctuary-error', () => { $('theater-message').textContent = 'The connection dropped. Close this and open it again to carry on.'; });
addEventListener('pagehide', savePosition);
$('close').onclick = closeVideo;
addEventListener('keydown', (event) => { if (event.key === 'Escape' && !document.fullscreenElement) closeVideo(); });

// ---- Music

function playSong(item) {
  playing = item;
  $('music').hidden = false;
  $('music-title').textContent = item.title;
  audio.src = `/media/${item.id}`;
  audio.play().catch(() => {});
  document.querySelectorAll('.song').forEach((b) => b.setAttribute('aria-current', String(b.dataset.id === item.id)));
  if ('mediaSession' in navigator) {
    navigator.mediaSession.metadata = new MediaMetadata({ title: item.title, artist: item.folder || 'Sanctuary' });
    navigator.mediaSession.setActionHandler('nexttrack', () => skip(1));
    navigator.mediaSession.setActionHandler('previoustrack', () => skip(-1));
  }
}
function skip(step) {
  const next = songs[songs.findIndex((s) => s.id === playing?.id) + step];
  if (next) playSong(next);
}
audio.addEventListener('ended', () => skip(1));
audio.addEventListener('error', () => { if (audio.src) $('music-title').textContent = "This browser can't play that song."; });

// ---- Everything else

$('speed').onclick = async () => {
  $('speed').disabled = true;
  notice('Testing the connection to your iPhone...');
  try {
    const time = async (mb) => {
      const began = performance.now();
      const response = await fetch(`/api/speed?mb=${mb}`);
      if (!response.ok) throw new Error('failed');
      return (await response.arrayBuffer()).byteLength * 8 / (performance.now() - began) / 1000; // megabits per second
    };
    let speed = await time(1);
    if (speed > 4) speed = await time(8);
    const verdict = speed >= 25 ? 'Great, even for big HD movies.' : speed >= 8 ? 'Good for most HD movies.'
      : speed >= 3 ? 'Fine for smaller videos. Big HD ones may pause to load.' : 'Good for music. Most videos will pause to load.';
    notice(`${speed.toFixed(speed < 10 ? 1 : 0)} Mbps. ${verdict}`);
  } catch { notice("The test didn't finish. Check that Sanctuary is still on."); }
  $('speed').disabled = false;
};
$('search').oninput = draw;
$('logout').onclick = async () => { await api('/api/logout', {}).catch(() => {}); audio.pause(); $('music').hidden = true; show('login'); };
$('login').querySelector('form').onsubmit = async (event) => {
  event.preventDefault();
  $('login-message').textContent = '';
  try {
    await api('/api/login', { password: $('password').value });
    $('password').value = '';
    await refresh();
  } catch (error) { $('login-message').textContent = error.message; }
};
document.addEventListener('visibilitychange', () => { if (!document.hidden && !$('home').hidden && $('theater').hidden) refresh().catch((e) => notice(e.message)); });
refresh().catch((error) => { if ($('login').hidden) { show('home'); notice(error.message); } });
