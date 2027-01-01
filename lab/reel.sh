set -euo pipefail
ROOT=$PWD; SDK=$(xcrun --sdk iphonesimulator --show-sdk-path); F="-target arm64-apple-ios17.0-simulator -isysroot $SDK"
if [ ! -d /tmp/reel/lib ]; then
git clone -q --depth 1 -b n8.0 https://github.com/FFmpeg/FFmpeg /tmp/ff; mkdir /tmp/b; cd /tmp/b
SDK=$(xcrun --sdk iphonesimulator --show-sdk-path); F="-target arm64-apple-ios17.0-simulator -isysroot $SDK"
/tmp/ff/configure --prefix=/tmp/reel --enable-cross-compile --target-os=darwin --arch=aarch64 --cc="clang $F" --as="clang $F" --host-cc="clang" --enable-pic --enable-static --disable-shared --disable-autodetect --disable-programs --disable-doc --disable-debug --disable-avdevice --disable-network --disable-hwaccels --disable-encoders --enable-encoder=flac --disable-muxers --enable-muxer=mp4 --disable-filters --enable-filter=yadif,scale,format,setsar > /dev/null
make -j$(sysctl -n hw.ncpu) install > make.log 2>&1 || { tail -30 make.log; exit 1; }
fi
cd $ROOT/Engine; go get tailscale.com@v1.106.8 2>/dev/null; go mod tidy 2>/dev/null
L="-L/tmp/reel/lib -lavfilter -lavformat -lavcodec -lswresample -lswscale -lavutil"
CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="clang $F" CGO_CFLAGS="-O2 -I/tmp/reel/include" CGO_LDFLAGS="$L" go build -tags reel -buildmode=c-archive -o ../build-engine/libSanctuaryEngine.a .
cp /tmp/reel/lib/*.a ../build-engine/
