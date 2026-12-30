// The video player. player/player.js (built from Web/) feeds it; captions.js handles captions.
import { $, api, clock, make, saved, size } from './common.js';
import { captionMenu, captionsOn, closeCaptions, openCaptions, toggleCaptions } from './captions.js';
import { icon } from './icons.js';

const theater = $('theater'), video = $('video'), seek = $('seek'), panel = $('panel');
let item = null, positions = {}, closed = () => {};
let feed = null;         // what player.js returned, if it's the one playing
let opening = null;      // calls off a video that's still being opened
let arriving = null;     // tells how fast data comes in
let turn = 0;            // goes up with every open, close and quality change, so late answers can be ignored
let version = 'full';    // 'full' or 'small'
let stalls = 0, dragging = false, idle = 0, pictured = false, backTo = null;

export const theaterOpen = () => !theater.hidden;

for (const [id, name] of [['close', 'back'], ['back10', 'back10'], ['ahead10', 'ahead10'], ['cc', 'captions'], ['quality', 'gear'], ['full', 'full']]) $(id).append(icon(name));

export function openTheater(what, known, whenClosed) {
  item = what; positions = known; closed = whenClosed;
  backTo = document.activeElement;
  theater.hidden = false;
  document.body.style.overflow = 'hidden';
  $('now-title').textContent = item.title;
  document.title = item.title;
  stalls = 0; pictured = item.art;
  $('tip').hidden = true;
  const speed = saved.get('speed', 0), wanted = saved.get('quality', 'auto');
  version = item.small && (wanted === 'small' || (wanted === 'auto' && tooSlow(speed))) ? 'small' : 'full';
  openCaptions(item, tip).then(marks);
  start(positions[item.id]?.at ?? 0);
  wake();
  $('play').focus({ preventScroll: true });
}

/** Would the full version need more than this connection manages? */
function tooSlow(speed) {
  const length = positions[item.id]?.duration || feed?.duration || video.duration;
  return speed > 0 && length > 0 && item.size * 8 / length / 1e6 > speed * 0.85;
}

async function start(at, skip = false) {
  const mine = ++turn, live = () => mine === turn;
  const url = `/media/${item.id}${version === 'small' ? '?v=small' : ''}`;
  stopFeed();
  busy();
  const go = () => video.play().catch(() => { spinner(); wake(); }); // browsers may want a tap first
  try {
    const { play } = await import('./player/player.js');
    if (!live()) return;
    opening = new AbortController();
    const result = await play(video, url, {
      at, skip, signal: opening.signal, onLoading: (rate) => { arriving = rate; },
      contents: version === 'full' ? () => api(`/api/contents/${item.id}`) : null,
    });
    if (!live()) return result.stop();
    feed = result;
    if (result.silent) tip("This browser can't play this video's sound.");
    go();
  } catch (error) {
    if (!live()) return;
    console.info('Letting the browser play it by itself:', error);
    const ext = version === 'small' ? 'mp4' : item.ext;
    if (!['mp4', 'm4v', 'mov', 'webm'].includes(ext)) return stopped(error);
    video.onerror = () => { if (live()) stopped(error); };
    video.src = url;
    if (at) video.currentTime = at;
    go();
  }
}

function stopFeed() {
  opening?.abort();
  opening = arriving = null;
  release();
  feed?.stop();
  feed = null;
  video.onerror = null;
  video.pause();
  video.removeAttribute('src');
  video.load();
}

function stopped(error) {
  const known = /can't|too old|no video|sign in|iPhone/i.test(error?.message ?? '');
  busy(`${known ? error.message : "This video wouldn't play in this browser."} You can still download it from its details.`, true);
  wake();
}

export function closeTheater() {
  if (theater.hidden) return;
  remember();
  turn++;
  stopFeed();
  closeCaptions();
  closePanel();
  if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  theater.hidden = true;
  document.body.style.overflow = '';
  document.title = 'Sanctuary';
  clearTimeout(idle);
  backTo?.focus?.();
  closed();
}

// ---- Remembering where you were

function remember() {
  if (!item || !Number.isFinite(video.duration) || !video.currentTime) return;
  const at = video.currentTime, duration = video.duration;
  if (at < 10 || at > duration * 0.95) delete positions[item.id];
  else positions[item.id] = { at, duration, when: Date.now() / 1000 };
  fetch(`/api/position/${item.id}`, { method: 'POST', body: JSON.stringify({ at, duration }), keepalive: true }).catch(() => {});
}
setInterval(() => {
  if (theater.hidden || video.paused) return;
  remember();
  const speed = feed?.speed() ?? 0;
  if (speed) saved.set('speed', speed);
  takePicture();
}, 10000);
addEventListener('pagehide', () => { if (theaterOpen()) remember(); });

/** iPhones can't look inside MKV files, so their covers come from here: a frame of the video while it plays. */
function takePicture() {
  if (pictured || video.currentTime < Math.min(60, video.duration * 0.1) || !video.videoWidth) return;
  const canvas = make('canvas');
  canvas.width = 640; canvas.height = Math.round(640 * video.videoHeight / video.videoWidth);
  const pen = canvas.getContext('2d');
  pen.drawImage(video, 0, 0, canvas.width, canvas.height);
  const { data } = pen.getImageData(0, 0, canvas.width, canvas.height);
  let light = 0;
  for (let i = 0; i < data.length; i += 400) light += data[i] + data[i + 1] + data[i + 2];
  if (light / (data.length / 400) < 120) return; // too dark, try again later
  pictured = true;
  canvas.toBlob((blob) => blob && api(`/api/art/${item.id}`, { body: blob }).catch(() => {}), 'image/jpeg', 0.8);
}

// ---- Loading and slow connections

function busy(text = '', final = false) {
  $('spinner').hidden = false;
  $('spinner').classList.toggle('stopped', final);
  $('spinner').lastElementChild.textContent = text;
}
function spinner() { $('spinner').hidden = true; }

// Loading is just the spinner, unless nothing arrives at all for a while.
let empty = 0;
setInterval(() => {
  const loading = !theater.hidden && !$('spinner').hidden && !$('spinner').classList.contains('stopped');
  empty = loading && arriving && arriving() < 0.02 ? empty + 1 : 0;
  if (loading) busy(empty > 12 ? "Nothing is coming in from your iPhone. Check that it's online and Sanctuary is on." : '');
}, 1000);

let tipTimer = 0;
function tip(text) {
  $('tip').textContent = text;
  $('tip').hidden = false;
  clearTimeout(tipTimer);
  tipTimer = setTimeout(() => { $('tip').hidden = true; }, 12000);
  wake();
}

let sought = 0;
video.addEventListener('seeking', () => { sought = performance.now(); });
video.addEventListener('waiting', () => {
  if (theater.hidden) return;
  busy();
  if (video.currentTime >= 1) hold();
  if (video.currentTime < 1 || performance.now() - sought < 15000) return; // starting or jumping, not falling behind
  stalls++;
  if (version !== 'full' || stalls < 2 || saved.get('quality', 'auto') !== 'auto') return;
  if (item.small) {
    version = 'small';
    tip('The connection is slow, so this is now the smaller copy.');
    start(video.currentTime);
  } else if (stalls === 2) {
    tip('This video needs a faster connection. In the Sanctuary app, tap it, then Make a smaller copy.');
  }
});
// Once it has run dry, collect a bit first. Otherwise it would play a second, stop, play a second...
let holding = 0;
function hold() {
  if (holding || !feed || performance.now() - sought < 3000) return;
  const since = performance.now(), mine = feed;
  video.playbackRate = 0;
  holding = setInterval(() => {
    const ready = feed === mine ? feed.readyTo() - video.currentTime : Infinity;
    const rest = video.duration - video.currentTime - 1;
    if (ready < Math.min(20, rest) && performance.now() - since < 45000 && sought < since) return;
    release();
    if (video.readyState > 2) spinner();
  }, 250);
}
function release() {
  clearInterval(holding);
  holding = 0;
  video.playbackRate = 1;
}
for (const event of ['playing', 'canplay']) video.addEventListener(event, () => { if (!holding) spinner(); });
// Some films trip up the browser's decoder after a jump. Opening it again nearly always gets past that.
let tripped = { when: 0, at: 0, times: 0 };
video.addEventListener('error', () => {
  if (theater.hidden || !feed) return;
  const now = performance.now(), at = video.currentTime;
  tripped = { when: now, at, times: now - tripped.when < 20000 && Math.abs(at - tripped.at) < 1 ? tripped.times + 1 : 1 };
  console.info('Opening it again:', video.error?.message);
  if (tripped.times > 3) return stopped(new Error("This video can't be played from here in this browser."));
  start(at, tripped.times > 1); // twice in the same place: go on from the next one, at most a few seconds later
});
video.addEventListener('sanctuary-error', () => busy('The connection dropped. Go back and open it again to carry on.', true));

// ---- Controls

let shown = 0; // when the controls last appeared
function wake() {
  if (theater.classList.contains('idle')) shown = performance.now();
  theater.classList.remove('idle');
  clearTimeout(idle);
  idle = setTimeout(() => { if (!video.paused && panel.hidden && !dragging) theater.classList.add('idle'); }, 3200);
}
for (const event of ['keydown', 'focusin']) theater.addEventListener(event, wake);
let resting = null; // where the mouse was when a click put the controls away
theater.addEventListener('pointermove', (e) => {
  if (e.pointerType === 'touch' || (resting && Math.hypot(e.clientX - resting.x, e.clientY - resting.y) < 12)) return;
  resting = null;
  wake();
});

const toggle = () => { if (video.paused) video.play().catch(() => {}); else video.pause(); };
const jump = (by) => { video.currentTime = Math.min(video.duration || 0, Math.max(0, video.currentTime + by)); wake(); };

// As in the iOS player, a tap only shows or hides the controls. Pausing takes the button in the middle.
// A double tap on the left or right side jumps.
let tapped = { when: 0, right: false };
theater.addEventListener('click', (event) => { // a click that made the controls appear isn't meant for what appeared under it
  if (event.detail && performance.now() - shown < 450 && event.target.closest('.middle')) event.stopPropagation();
}, true);
theater.addEventListener('click', (event) => {
  if (event.target.closest('button, input, select, .bottom, #panel')) return;
  if (!panel.hidden) return closePanel();
  const now = performance.now(), side = event.clientX / innerWidth, right = side > 0.65;
  if (now - tapped.when < 320 && right === tapped.right && (right || side < 0.35)) { jump(right ? 10 : -10); tapped.when = now; return; }
  tapped = { when: now, right };
  if (theater.classList.contains('idle')) return wake();
  clearTimeout(idle);
  theater.classList.add('idle');
  resting = event.pointerType === 'touch' ? null : { x: event.clientX, y: event.clientY };
});

$('close').onclick = closeTheater;
$('play').onclick = toggle;
$('back10').onclick = () => jump(-10);
$('ahead10').onclick = () => jump(10);
$('mute').onclick = () => { video.muted = !video.muted; };
$('volume').oninput = (event) => { video.volume = +event.target.value; video.muted = false; };
$('full').onclick = () => {
  if (document.fullscreenElement) document.exitFullscreen();
  else if (theater.requestFullscreen) theater.requestFullscreen().catch(() => {});
  else video.webkitEnterFullscreen?.();
};
document.addEventListener('fullscreenchange', () => {
  $('full').replaceChildren(icon(document.fullscreenElement ? 'small' : 'full'));
  $('full').setAttribute('aria-label', document.fullscreenElement ? 'Leave full screen' : 'Full screen');
});

function marks() {
  $('play').replaceChildren(icon(video.paused ? 'play' : 'pause'));
  $('play').setAttribute('aria-label', video.paused ? 'Play' : 'Pause');
  const silent = video.muted || video.volume === 0;
  $('mute').replaceChildren(icon(silent ? 'silent' : 'sound'));
  $('mute').setAttribute('aria-label', silent ? 'Turn sound on' : 'Mute');
  $('volume').value = silent ? 0 : video.volume;
  $('volume').style.setProperty('--fill', `${silent ? 0 : video.volume * 100}%`);
  $('cc').style.color = captionsOn() ? 'var(--accent)' : '';
}
for (const event of ['play', 'pause', 'volumechange']) video.addEventListener(event, () => { marks(); wake(); });
video.addEventListener('pause', () => { if (theaterOpen()) remember(); });
video.addEventListener('ended', () => { wake(); remember(); });

function progress() {
  const length = video.duration;
  if (!Number.isFinite(length)) { $('clock').textContent = ''; return; }
  const at = dragging ? +seek.value : video.currentTime;
  seek.max = length;
  if (!dragging) seek.value = at;
  seek.setAttribute('aria-valuetext', `${clock(at)} of ${clock(length)}`);
  seek.style.setProperty('--fill', `${at / length * 100}%`);
  $('clock').textContent = `${clock(at)} / ${clock(length)}`;
  let loaded = 0;
  for (let i = 0; i < video.buffered.length; i++) if (video.buffered.start(i) <= at + 0.5) loaded = Math.max(loaded, video.buffered.end(i));
  if (feed) loaded = feed.readyTo();
  $('loaded').style.width = `${loaded / length * 100}%`;
}
for (const event of ['timeupdate', 'progress', 'durationchange', 'seeked']) video.addEventListener(event, progress);
setInterval(() => { if (!theater.hidden && video.paused) progress(); }, 1000); // it keeps loading meanwhile
seek.addEventListener('input', () => {
  dragging = true;
  const share = seek.value / seek.max;
  $('seek-time').hidden = false;
  $('seek-time').textContent = clock(seek.value);
  $('seek-time').style.left = `calc(9px + ${share} * (100% - 18px))`;
  progress();
  wake();
});
seek.addEventListener('change', () => {
  video.currentTime = +seek.value;
  dragging = false;
  $('seek-time').hidden = true;
  wake();
});

addEventListener('keydown', (event) => {
  if (theater.hidden || event.metaKey || event.ctrlKey || event.altKey) return;
  const onButton = event.target.closest?.('button'), onRange = event.target.type === 'range';
  const key = event.key.toLowerCase();
  if (event.target.matches?.('select, input:not([type=range])') && key !== 'escape') return; // typing
  if (key === 'escape') { if (!panel.hidden) closePanel(); else if (!document.fullscreenElement) closeTheater(); return; }
  if ((key === ' ' && !onButton) || key === 'k') toggle();
  else if (key === 'arrowleft' && !onRange || key === 'j') jump(-10);
  else if (key === 'arrowright' && !onRange || key === 'l') jump(10);
  else if (key === 'm') $('mute').click();
  else if (key === 'f') $('full').click();
  else if (key === 'c') toggleCaptions().then(marks, (error) => tip(error.message));
  else return;
  event.preventDefault();
});

// ---- Menus

function closePanel() {
  panel.hidden = true;
  for (const id of ['cc', 'quality']) $(id).setAttribute('aria-expanded', 'false');
  wake();
}
function openPanel(button, fill) {
  const same = button.getAttribute('aria-expanded') === 'true';
  closePanel();
  if (same) return;
  button.setAttribute('aria-expanded', 'true');
  fill();
  panel.hidden = false;
  wake();
}
$('cc').onclick = () => openPanel($('cc'), () => captionMenu(panel, marks));
$('quality').onclick = () => openPanel($('quality'), qualityMenu);

function qualityMenu() {
  const wanted = saved.get('quality', 'auto');
  const choice = (key, label, note) => {
    const b = make('button', 'choice', make('span', '', label, make('small', '', note)));
    b.setAttribute('role', 'menuitemradio');
    b.setAttribute('aria-checked', String(key === wanted));
    b.onclick = () => {
      saved.set('quality', key);
      closePanel();
      stalls = 0;
      const next = item.small && (key === 'small' || (key === 'auto' && tooSlow(saved.get('speed', 0)))) ? 'small' : 'full';
      if (next !== version) { version = next; start(video.currentTime); }
    };
    return b;
  };
  const rate = (bytes) => { const length = video.duration; return length ? `${size(bytes)}, needs ${(bytes * 8 / length / 1e6).toFixed(1)} Mbps` : size(bytes); };
  const rows = [make('h3', '', 'Quality'), choice('auto', 'Automatic', 'Best picture this connection can carry')];
  rows.push(choice('full', 'Original', rate(item.size)));
  if (item.small) rows.push(choice('small', 'Smaller copy', rate(item.small)));
  else rows.push(make('p', 'quiet', 'For slow connections, the Sanctuary app can make a smaller copy: tap the video there.'));
  const speed = feed?.speed() || saved.get('speed', 0);
  if (speed) rows.push(make('p', 'quiet', `Your connection lately: about ${speed.toFixed(speed < 10 ? 1 : 0)} Mbps`));
  panel.replaceChildren(...rows);
}
