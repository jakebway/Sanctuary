#!/usr/bin/env bash
# Builds an UNSIGNED Sanctuary.ipa (FlareStore or any sideloader signs it when you install). Needs a Mac with Xcode, Go and XcodeGen.
set -uo pipefail
cd "$(dirname "$0")/.."
SUMMARY="${GITHUB_STEP_SUMMARY:-/dev/null}"
LOG=build-ipa.log
: > "$LOG"

fail() {
  {
    echo "## Build failed"
    echo "Copy the lines below and paste them to Claude:"
    echo '```'
    grep -E "error:|fatal error|undefined|cannot |go: |\.go:[0-9]+" "$LOG" | sort -u | head -40
    echo '```'
  } >> "$SUMMARY"
  exit 1
}

echo "::group::Server engine (Go)"
rm -rf build build-engine Sanctuary.xcodeproj
mkdir build-engine
SDK="$(xcrun --sdk iphoneos --show-sdk-path)"
( cd Engine && CGO_ENABLED=1 GOOS=ios GOARCH=arm64 \
    CC="$(xcrun --sdk iphoneos --find clang)" \
    CGO_CFLAGS="-isysroot $SDK -arch arm64 -miphoneos-version-min=17.0" \
    CGO_LDFLAGS="-isysroot $SDK -arch arm64 -miphoneos-version-min=17.0" \
    go build -trimpath -ldflags "-s -w" -buildmode=c-archive -o ../build-engine/libSanctuaryEngine.a . ) 2>&1 | tee -a "$LOG"
[ "${PIPESTATUS[0]}" -eq 0 ] || fail
echo "::endgroup::"

echo "::group::App (Xcode)"
xcodegen generate --spec project.yml || exit 1
xcodebuild -project Sanctuary.xcodeproj -scheme Sanctuary -configuration Release -sdk iphoneos \
  -destination 'generic/platform=iOS' -derivedDataPath build \
  CURRENT_PROJECT_VERSION="${GITHUB_RUN_NUMBER:-1}" \
  CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="" build 2>&1 | tee -a "$LOG"
[ "${PIPESTATUS[0]}" -eq 0 ] || fail
echo "::endgroup::"

APP=build/Build/Products/Release-iphoneos/Sanctuary.app
BIN="$APP/Sanctuary"
[ -f "$BIN" ] || { echo "Could not find the built app" >&2; exit 1; }

# iPhone Duo (iOS 27) leaves a blank strip beside apps linked against an older SDK, so mark this as built with 27.1.
if xcrun vtool -set-build-version ios 17.0 27.1 -replace -output "$BIN.new" "$BIN"; then
  mv "$BIN.new" "$BIN" && chmod +x "$BIN"
else
  echo "::warning::Could not stamp the SDK version (the iPhone Duo may show a strip)"
fi
for kv in "DTPlatformVersion:27.1" "DTSDKName:iphoneos27.1"; do
  /usr/libexec/PlistBuddy -c "Set :${kv%%:*} ${kv#*:}" "$APP/Info.plist" 2>/dev/null ||
    /usr/libexec/PlistBuddy -c "Add :${kv%%:*} string ${kv#*:}" "$APP/Info.plist"
done

rm -rf Payload Sanctuary.ipa
mkdir Payload && cp -R "$APP" Payload/ && zip -qry Sanctuary.ipa Payload && rm -rf Payload
ls -lh Sanctuary.ipa
