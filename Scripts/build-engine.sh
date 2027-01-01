#!/usr/bin/env bash
# Builds the server engine (Go) for iPhone on LINUX, with no Mac and no Apple SDK: Zig supplies the compiler and the
# open-source Darwin headers. Needs Go, LLVM (llvm-ar, llvm-nm, ld64.lld) and `pip install ziglang`.
# Needs the video reader in build-reel (Scripts/build-reel.sh ios build-reel).
# Result: build-engine/libSanctuaryEngine.a
set -euo pipefail
cd "$(dirname "$0")/.."
TOOLS="$(mktemp -d)"
ZIG="$(python3 -c 'import ziglang, os; print(os.path.dirname(ziglang.__file__))')"
cat > "$TOOLS/cc" <<EOF
#!/usr/bin/env bash
exec "$ZIG/zig" cc -target aarch64-ios.17.0 -isystem "$ZIG/lib/libc/include/any-darwin-any" -L"$ZIG/lib/libc/darwin" "\$@"
EOF
printf '#!/usr/bin/env bash\nexec llvm-ar --format=darwin "$@"\n' > "$TOOLS/ar"
chmod +x "$TOOLS/cc" "$TOOLS/ar"

REEL="$PWD/build-reel"
( cd Engine && CGO_CFLAGS="-O2 -I$REEL/include" CGO_LDFLAGS="-L$REEL -lSanctuaryReel" CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="$TOOLS/cc" AR="$TOOLS/ar" \
    go build -tags reel -trimpath -ldflags "-s -w" -buildmode=c-archive -o "$TOOLS/raw.a" . )

# Pack it again so it has the index that Apple's and LLVM's linkers insist on.
mkdir "$TOOLS/objects"
( cd "$TOOLS/objects" && llvm-ar x ../raw.a && llvm-ar x "$REEL/libSanctuaryReel.a" )
llvm-ar --format=darwin rcs "$TOOLS/libSanctuaryEngine.a" "$TOOLS"/objects/*.o

# Prove that it links into an iPhone program and has every function the app calls.
FUNCTIONS="$(grep -oE 'Sanctuary[A-Za-z]+\(' Sanctuary/App/Bridging.h | tr -d '(')"
{
  cat Sanctuary/App/Bridging.h
  echo 'void *all[] = {'
  for f in $FUNCTIONS; do echo "  (void *)&$f,"; done
  echo '}; int main(void) { return all[0] == 0; }'
} > "$TOOLS/test.c"
"$TOOLS/cc" -c "$TOOLS/test.c" -o "$TOOLS/test.o"
ld64.lld -arch arm64 -platform_version ios 17.0 27.1 -undefined dynamic_lookup -L"$TOOLS" -lSanctuaryEngine \
  "$TOOLS/test.o" -o "$TOOLS/test"
llvm-nm "$TOOLS/test" > "$TOOLS/symbols"
for f in $FUNCTIONS; do
  grep -q " T _$f\$" "$TOOLS/symbols" || { echo "missing from the engine: $f" >&2; exit 1; }
done

# Nothing may be missing, or the app won't build. CF and Sec are Apple's frameworks, the rest must be in the system library.
llvm-nm "$TOOLS/libSanctuaryEngine.a" 2>/dev/null > "$TOOLS/all"
awk '$1=="U"{print $2}' "$TOOLS/all" | sort -u > "$TOOLS/needed"
{ awk 'NF==3{print $3}' "$TOOLS/all"; grep -oE "_[A-Za-z0-9_\$]+" "$ZIG/lib/libc/darwin/libSystem.tbd"; } | sort -u > "$TOOLS/there"
MISSING="$(comm -23 "$TOOLS/needed" "$TOOLS/there" | grep -vE '^_(k?CF|k?Sec)[A-Z]' || true)"
[ -z "$MISSING" ] || { echo "nowhere to be found: $MISSING" >&2; exit 1; }

mkdir -p build-engine
mv -f "$TOOLS/libSanctuaryEngine.a" build-engine/
ls -lh build-engine
