// Builds the player for the website: npm run build
import { build } from 'esbuild';
import { readFile, rm } from 'node:fs/promises';

const out = '../Engine/media/web/player';
await rm(out, { recursive: true, force: true });

// mediabunny hands over a piece of video only when the next full picture arrives. That can be 10 seconds and more than
// 10 MB later, all of which has to load before anything shows. Browsers don't need that. So also allow it at other
// places where every earlier picture has come in, about twice a second.
const changes = [
  ["if (sample.type === 'key') {\n            this.processTimestamps(trackData, sample);\n        }",
    `if (sample.type === 'key') {
            this.processTimestamps(trackData, sample);
        } else if (this.isFragmented && trackData.timestampProcessingQueue.length > 1) {
            const queue = trackData.timestampProcessingQueue;
            if (sample.timestamp - queue[0].timestamp >= 0.5 && queue.every((x) => x.timestamp < sample.timestamp)) {
                this.processTimestamps(trackData);
                sample.settled = true;
            }
        }`],
  ["return sample.type === 'key';", "return sample.type === 'key' || sample.settled;"],
  ["return firstQueuedSample.type === 'key';", "return firstQueuedSample.type === 'key' || firstQueuedSample.settled;"],
];

// Films with "open" groups of pictures (many Blu-ray copies) have only one starting point by the strictest rule, which
// mediabunny applies in Chrome. Then every jump loads the film from its beginning. Chrome's player does take the others.
const starts = [['type === AvcNalUnitType.SEI && !isChromium()', 'type === AvcNalUnitType.SEI']];

const patches = {
  name: 'patches',
  setup: (b) => b.onLoad({ filter: /mediabunny\/dist\/.*\/(isobmff-muxer|codec-data)\.js$/ }, async ({ path }) => {
    let code = await readFile(path, 'utf8');
    for (const [before, after] of path.endsWith('codec-data.js') ? starts : changes) {
      if (code.split(before).length !== 2) throw new Error(`mediabunny changed, so build.js has to as well: ${before}`);
      code = code.replace(before, () => after);
    }
    return { contents: code };
  }),
};

await build({ entryPoints: ['player.js'], bundle: true, splitting: true, format: 'esm', minify: true, target: 'es2022', outdir: out, plugins: [patches] });
