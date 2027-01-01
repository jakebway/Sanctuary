#!/usr/bin/env bash
# Builds the parts of FFmpeg (LGPL) that read every kind of video, for iPhone, on LINUX. Uses Zig like build-engine.sh.
# Takes about 10 minutes and only needs doing when this file changes, so the result is kept on the "reel" branch.
# Usage: build-reel.sh ios|host <folder for the result>. "host" builds the same for this computer, to run the tests.
set -euo pipefail
TARGET="$1"; mkdir -p "$2"; OUT="$(cd "$2" && pwd)"
VERSION=n8.0
WORK="$(mktemp -d)"
SOURCE="${FFMPEG_SOURCE:-$WORK/source}"
[ -d "$SOURCE" ] || git clone -q --depth 1 -b "$VERSION" https://github.com/FFmpeg/FFmpeg "$SOURCE"

# Everything that reads, and next to nothing that writes: MP4 pieces for Apple's player, with FLAC for sound it can't play.
OPTIONS=(--prefix="$OUT" --enable-pic --enable-static --disable-shared --disable-autodetect --disable-programs --disable-doc
  --disable-debug --disable-avdevice --disable-network --disable-hwaccels --disable-encoders --enable-encoder=flac
  --disable-muxers --enable-muxer=mp4 --disable-filters --enable-filter=yadif,scale,format,setsar)

[ "$TARGET" = ios ] || OPTIONS+=(--disable-x86asm --enable-encoder=mpeg4) # the tests' stand-in for the iPhone's video chip
if [ "$TARGET" = ios ]; then
  ZIG="$(python3 -c 'import ziglang, os; print(os.path.dirname(ziglang.__file__))')"
  cat > "$WORK/cc" <<EOF
#!/usr/bin/env bash
exec "$ZIG/zig" cc -target aarch64-ios.17.0 -isystem "$ZIG/lib/libc/include/any-darwin-any" "\$@"
EOF
  # FFmpeg checks which functions the system has by linking small programs. Zig only lists those of macOS, which iOS shares.
  sed -E 's/arm64e\.x1-macos/arm64-ios/g; s/, *arm64e\.x1-maccatalyst//g; s/arm64e\.x1-maccatalyst/arm64-ios-simulator/g' \
    "$ZIG/lib/libc/darwin/libSystem.tbd" > "$WORK/libSystem.tbd"
  cat > "$WORK/ld" <<EOF
#!/usr/bin/env bash
args=()
for a in "\$@"; do case "\$a" in -Wl,*|-lm|-f*|-l*|-pthread) ;; *) args+=("\$a") ;; esac; done
exec ld64.lld -arch arm64 -platform_version ios 17.0 27.1 -L"$WORK" -lSystem "\${args[@]}"
EOF
  printf '#!/usr/bin/env bash\nexec llvm-ar --format=darwin "$@"\n' > "$WORK/ar"
  chmod +x "$WORK/cc" "$WORK/ld" "$WORK/ar"
  OPTIONS+=(--enable-cross-compile --target-os=darwin --arch=aarch64 --cc="$WORK/cc" --as="$WORK/cc" --ld="$WORK/ld" --ar="$WORK/ar"
    --nm=llvm-nm --ranlib=true --strip=true --host-cc=cc --extra-cflags=-fno-sanitize=undefined)
fi

mkdir "$WORK/build" && cd "$WORK/build"
"$SOURCE/configure" "${OPTIONS[@]}" || { tail -40 ffbuild/config.log; exit 1; }
grep -E 'HAVE_(NEON|THREADS|STDATOMIC_H|PTHREADS) ' config.h config_components.h 2>/dev/null || true
make -j"$(nproc)" > make.log 2>&1 || { grep -E "error|Error" make.log | head -30; exit 1; }
make install > /dev/null

if [ "$TARGET" = ios ]; then # one library instead of six
  mkdir "$WORK/objects"
  find lib* -name '*.o' | while read -r o; do cp "$o" "$WORK/objects/reel-${o//\//-}"; done # some files share a name
  llvm-strip -S "$WORK"/objects/*.o # without the notes for debuggers, which are most of it
  llvm-ar --format=darwin rcs "$OUT/libSanctuaryReel.a" "$WORK"/objects/*.o
  rm -r "$OUT/lib"
fi
ls -lh "$OUT"
