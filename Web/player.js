// Plays videos, including ones browsers normally refuse (mostly MKV, or Dolby AC-3 sound), and loads them over several
// connections at once (loader.js), which is much faster than a browser's own single one. The picture is NOT re-encoded: this browser repackages it piece by piece while you watch, so the phone
// only has to send the file. Sound is converted here too, but only when the browser can't play it.
import {
  ALL_FORMATS, AudioSampleSink, AudioSampleSource, canEncodeAudio, EncodedAudioPacketSource, EncodedPacketSink,
  EncodedVideoPacketSource, Input, Mp4OutputFormat, Output, AppendOnlyStreamTarget, CustomSource,
} from 'mediabunny';
import { Loader } from './loader.js';

const AHEAD = 90;   // seconds to load ahead of what's being watched
const BEHIND = 30;  // seconds to keep for rewinding

const Media = globalThis.ManagedMediaSource ?? globalThis.MediaSource;

export class CantPlay extends Error { name = 'CantPlay'; }

const dolby = () => import('@mediabunny/ac3');
const aac = async () => (await canEncodeAudio('aac')) ? null : import('@mediabunny/aac-encoder');

/**
 * Some files have no table of contents, so the only way to learn how long they are is to hop through all of it, which
 * takes forever over the internet. The iPhone makes one instead (contents.go), and this hands it to mediabunny.
 * mediabunny has no official way in, so this relies on its insides. Check it when updating the version in package.json.
 */
async function addContents(input, get) {
  const demuxer = await input._getDemuxer();
  if (demuxer.isFragmented) {
    const tracks = demuxer.tracks.filter((t) => t.fragmentLookupTable?.length === 0);
    if (!tracks.length) return;
    const contents = await get();
    for (const track of tracks) {
      const points = contents[track.id] ?? [];
      for (let i = 0; i < points.length; i += 2) track.fragmentLookupTable.push({ timestamp: points[i], moofOffset: points[i + 1], trunNumber: 1, sampleNumber: 1 });
    }
  } else if (demuxer.segments?.[0]?.tracks.every((t) => t.cuePoints?.length === 0)) {
    const points = (await get())[''] ?? [], [segment] = demuxer.segments;
    for (const track of segment.tracks) {
      track.cuePoints = [];
      for (let i = 0; i < points.length; i += 2) track.cuePoints.push({ time: points[i], trackId: track.id, clusterPosition: points[i + 1] });
    }
  }
}

/**
 * Starts playing url in the video element. contents() asks the iPhone for a table of contents. signal calls it off.
 * skip starts at the next possible place after that moment instead of before it.
 * onLoading gets a function that tells how fast data arrives, before anything plays. Returns a way to stop it.
 */
export async function play(video, url, { at: startAt = 0, contents, signal, onLoading, skip = false } = {}) {
  if (!Media) throw new CantPlay('This browser is too old for this video. Try Chrome, Edge or Safari.');
  const loader = new Loader(url);
  const file = new CustomSource({ getSize: () => loader.size(), read: (from, to) => loader.read(from, to), maxCacheSize: 8 * 1024 * 1024 });
  // mediabunny reads two places at once at most. After a jump, those may both be waiting for the phone's signal to come
  // back, while what's needed now is already here.
  if (file._orchestrator?.options) file._orchestrator.options.maxWorkerCount = 16;
  const input = new Input({ formats: ALL_FORMATS, source: file });
  const giveUp = () => { input.dispose(); loader.stop(); };
  onLoading?.(() => loader.arriving());
  signal?.addEventListener('abort', giveUp, { once: true });
  let vTrack, aTrack, duration;
  try {
    if (!(await input.canRead())) throw new CantPlay("Browsers can't open this kind of file. An MP4 or MKV version will work.");
    [vTrack, aTrack] = await Promise.all([input.getPrimaryVideoTrack(), input.getPrimaryAudioTrack()]);
    if (!vTrack) throw new CantPlay("There's no video in this file.");
    // Phone videos filmed upright carry a "turn me" note that only the browser's own player follows everywhere.
    if (await vTrack.getRotation()) throw new CantPlay('This video is stored sideways.');
    if (contents) await addContents(input, contents).catch((error) => console.info('No table of contents:', error));
    // Get what Dolby sound needs while still looking through the file: together they're half a megabyte.
    if (['ac3', 'eac3'].includes(await aTrack?.getCodec())) for (const helper of [dolby, aac]) helper().catch(() => {});
    duration = (await input.getDurationFromMetadata()) || (await input.computeDuration());
  } catch (error) {
    giveUp();
    throw error;
  }

  const vName = await vTrack.getCodecParameterString();
  const vCodec = await vTrack.getCodec();
  if (!vName || !Media.isTypeSupported(`video/mp4; codecs="${vName}"`)) {
    giveUp();
    const kind = { hevc: 'HEVC (H.265)', av1: 'AV1', vp9: 'VP9' }[vCodec] ?? 'an uncommon format';
    throw new CantPlay(`This video uses ${kind}, which this browser can't show. ${vCodec === 'hevc' ? 'Safari on an iPhone, iPad or Mac usually can.' : 'Another browser might.'}`);
  }

  let aName = null, aCodec = null, convert = false;
  if (aTrack) {
    aName = await aTrack.getCodecParameterString();
    aCodec = await aTrack.getCodec();
    if (!aName || !Media.isTypeSupported(`video/mp4; codecs="${vName},${aName}"`)) {
      if (aCodec === 'ac3' || aCodec === 'eac3') (await dolby()).registerAc3Decoder();
      if (await aTrack.canDecode()) {
        if (!(await canEncodeAudio('aac'))) (await aac()).registerAacEncoder();
        convert = true;
        aName = 'mp4a.40.2';
      } else {
        aTrack = null; // picture without sound is better than nothing; the page says so
      }
    }
  }
  const silent = !aTrack && !!aCodec;

  const source = new Media();
  video.disableRemotePlayback = true; // Safari asks for this with ManagedMediaSource
  const objectURL = URL.createObjectURL(source);
  video.src = objectURL;
  await new Promise((done) => source.addEventListener('sourceopen', done, { once: true }));
  source.duration = duration;
  const buffer = source.addSourceBuffer(`video/mp4; codecs="${aTrack ? `${vName},${aName}` : vName}"`);

  const vSink = new EncodedPacketSink(vTrack);
  let run = 0;          // each seek starts a new run; older ones notice and quit
  let stopped = false;
  let output = null;
  let target = 0;       // where the newest run starts
  let from = 0, sent = 0; // what it covers so far

  const settled = () => buffer.updating
    ? new Promise((done) => buffer.addEventListener('updateend', done, { once: true })) : Promise.resolve();
  const bufferedTo = () => {
    const t = video.currentTime;
    for (let i = 0; i < buffer.buffered.length; i++) {
      if (t >= buffer.buffered.start(i) - 0.5 && t <= buffer.buffered.end(i) + 0.1) return buffer.buffered.end(i);
    }
    return null;
  };
  const pause = (ms) => new Promise((done) => setTimeout(done, ms));

  async function append(data, mine) {
    for (;;) {
      await settled();
      if (mine !== run || stopped) return;
      try {
        buffer.appendBuffer(data);
        await settled();
        return;
      } catch (error) {
        if (error.name !== 'QuotaExceededError') throw error;
        // The browser's memory is full: forget what was already watched, then try again.
        const old = video.currentTime - 10;
        if (old > 0 && buffer.buffered.length && buffer.buffered.start(0) < old) {
          buffer.remove(0, old);
          await settled();
        } else {
          await pause(1000);
        }
      }
    }
  }

  async function load(time) {
    const mine = ++run;
    from = sent = time;
    loader.eager = true;
    loader.jump();
    const live = () => mine === run && !stopped;
    output?.cancel().catch(() => {});
    await settled();
    if (!live()) return;
    if (buffer.buffered.length) {
      buffer.remove(0, Infinity);
      await settled();
    }
    let first = (await vSink.getKeyPacket(time, { verifyKeyPackets: true })) ?? (await vSink.getFirstKeyPacket({ verifyKeyPackets: true }));
    if (!live() || !first) return;
    if (skip) {
      skip = false;
      const next = await vSink.getNextKeyPacket(first, { verifyKeyPackets: true });
      if (!live()) return;
      if (next) { first = next; target = from = sent = next.timestamp; video.currentTime = next.timestamp + 0.05; }
    }
    const base = Math.max(0, first.timestamp);
    from = Math.min(base, target);
    buffer.timestampOffset = base;

    const out = new Output({
      format: new Mp4OutputFormat({ fastStart: 'fragmented', minimumFragmentDuration: 1 }),
      target: new AppendOnlyStreamTarget(new WritableStream({ write: (chunk) => append(chunk, mine) })),
    });
    output = out;
    const vOut = new EncodedVideoPacketSource(vCodec);
    out.addVideoTrack(vOut);
    let aOut = null;
    if (aTrack) {
      aOut = convert
        ? new AudioSampleSource({ codec: 'aac', bitrate: 160_000, transform: { numberOfChannels: 2 } })
        : new EncodedAudioPacketSource(aCodec);
      out.addAudioTrack(aOut);
    }
    await out.start();

    const wait = async (timestamp) => {
      while (live() && timestamp > Math.max(video.currentTime, time) + AHEAD) await pause(250);
      return live();
    };
    const sendVideo = async () => {
      const meta = { decoderConfig: await vTrack.getDecoderConfig() };
      for await (const packet of vSink.packets(first, undefined, { verifyKeyPackets: true })) {
        if (packet.timestamp < base) continue; // belongs to the group before, and can't be shown without it
        if (!(await wait(packet.timestamp))) return;
        sent = Math.max(sent, packet.timestamp);
        await vOut.add(packet.clone({ timestamp: packet.timestamp - base }), meta);
      }
      if (live()) vOut.close();
    };
    const sendAudio = async () => {
      if (!aOut) return;
      if (convert) {
        for await (const sample of new AudioSampleSink(aTrack).samples(base)) {
          if (sample.timestamp >= base && (await wait(sample.timestamp))) {
            sample.setTimestamp(sample.timestamp - base);
            await aOut.add(sample);
          }
          sample.close();
          if (!live()) return;
        }
      } else {
        const sink = new EncodedPacketSink(aTrack);
        const meta = { decoderConfig: await aTrack.getDecoderConfig() };
        const start = (await sink.getPacket(base)) ?? (await sink.getFirstPacket());
        if (start) {
          for await (const packet of sink.packets(start)) {
            if (packet.timestamp < base) continue;
            if (!(await wait(packet.timestamp))) return;
            await aOut.add(packet.clone({ timestamp: packet.timestamp - base }), meta);
          }
        }
      }
      if (live()) aOut.close();
    };
    await Promise.all([sendVideo(), sendAudio()]);
    if (!live()) return;
    await out.finalize();
    await settled();
    if (live() && source.readyState === 'open') source.endOfStream();
  }

  const start = (time) => {
    const loading = load(target = time), mine = run;
    loading.catch((error) => {
      if (stopped || mine !== run) return;
      console.error(error);
      video.dispatchEvent(new CustomEvent('sanctuary-error', { detail: error }));
    });
  };
  const onSeek = () => {
    const t = video.currentTime;
    if (bufferedTo() !== null) return;
    // Already on its way? Starting over would only take longer.
    const kept = buffer.buffered.length ? buffer.buffered.start(0) : from;
    if (t >= Math.max(from, kept) - 0.1 && t <= Math.max(sent, target) + 5) return;
    start(t);
  };
  video.addEventListener('seeking', onSeek);
  const tidy = setInterval(() => {
    if (!buffer.updating && source.readyState !== 'closed' && buffer.buffered.length && buffer.buffered.start(0) < video.currentTime - BEHIND * 2) {
      buffer.remove(0, video.currentTime - BEHIND);
    }
  }, 5000);

  start(startAt);
  if (startAt > 0) video.currentTime = startAt;

  return {
    silent,
    duration,
    /** Megabits per second lately, or 0 if unknown. */
    speed: () => loader.speed(),
    /** Up to which moment it could play without a connection, roughly. */
    readyTo() {
      const here = bufferedTo();
      if (here === null) return video.currentTime;
      return Math.min(duration, Math.max(here, sent) + loader.ready() * duration / loader.length);
    },
    arriving: () => loader.arriving(),
    converted: convert,
    stop() {
      stopped = true;
      clearInterval(tidy);
      video.removeEventListener('seeking', onSeek);
      output?.cancel().catch(() => {});
      URL.revokeObjectURL(objectURL);
      giveUp();
    },
  };
}
