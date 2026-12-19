#!/usr/bin/env bash
set -euo pipefail

# ── Platform guard ─────────────────────────────────────────────────────────
if [[ "$(uname -s)" != "Darwin" ]]; then
    echo "error: this script only runs on macOS (Darwin)" >&2
    exit 1
fi

# ── Paths ──────────────────────────────────────────────────────────────────
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
GUI_ASSETS="$PROJECT_ROOT/tools/neoviolet-gui/assets"

APP_NAME="NeoViolet"
BUNDLE_ID="org.aurorast.neovioletgui"

: "${VERSION:?use make package/osxappbundle to supply VERSION}"
: "${BUILD:?use make package/osxappbundle to supply BUILD}"
: "${MACOS_MIN:?use make package/osxappbundle to supply MACOS_MIN}"
: "${PACKAGE_INPUT_DIR:?missing PACKAGE_INPUT_DIR}"
: "${PACKAGE_OUTPUT_DIR:?missing PACKAGE_OUTPUT_DIR}"
: "${LIBOPENMPT_DYLIB:?missing LIBOPENMPT_DYLIB; run make deps/openmpt/macos or set its path}"
INPUT_DIR="$(cd "$PACKAGE_INPUT_DIR" && pwd -P)"
# Some Xcode versions accept only one architecture per verification.
verify_universal() {
    lipo "$1" -verify_arch arm64
    lipo "$1" -verify_arch x86_64
}
for bin in neoviolet-gui neoviolet apecli; do
    if [[ ! -f "$INPUT_DIR/$bin" ]]; then
        echo "error: missing input: $INPUT_DIR/$bin" >&2
        exit 1
    fi
    verify_universal "$INPUT_DIR/$bin"
done
if [[ ! -f "$LIBOPENMPT_DYLIB" ]]; then
    echo "error: missing libopenmpt: $LIBOPENMPT_DYLIB; run make deps/openmpt/macos or set LIBOPENMPT_DYLIB" >&2
    exit 1
fi
verify_universal "$LIBOPENMPT_DYLIB"
# Prebuilt releases embed their decoders. Reject a Homebrew/MacPorts dependency
# that would make the bundle work only on the packaging machine.
load_commands="$(otool -arch all -l "$LIBOPENMPT_DYLIB")"
dependencies="$(printf '%s\n' "$load_commands" | awk '
    $1 == "cmd" { load = ($2 ~ /^LC_(LOAD|LOAD_WEAK|REEXPORT|LOAD_UPWARD)_DYLIB$/) }
    load && $1 == "name" { print $2; load = 0 }
')"
while IFS= read -r dependency; do
    case "$dependency" in
        '' | /usr/lib/* | /System/Library/*) ;;
        *) echo "error: libopenmpt has a non-system dependency: $dependency" >&2; exit 1 ;;
    esac
done <<< "$dependencies"

mkdir -p "$PACKAGE_OUTPUT_DIR"
OUTPUT_DIR="$(cd "$PACKAGE_OUTPUT_DIR" && pwd -P)"
FINAL_APP_DIR="$OUTPUT_DIR/${APP_NAME}.app"
tmp="$(mktemp -d "$OUTPUT_DIR/.neoviolet-bundle.XXXXXX")"
cleanup() {
    status=$?
    trap - EXIT
    if [[ -e "$tmp/old" && ! -e "$FINAL_APP_DIR" ]]; then
        if ! mv "$tmp/old" "$FINAL_APP_DIR"; then
            echo "error: could not restore bundle; previous bundle is at $tmp/old" >&2
            exit 1
        fi
    fi
    rm -rf "$tmp"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
APP_DIR="$tmp/new"
CONTENTS_DIR="$APP_DIR/Contents"
MACOS_DIR="$CONTENTS_DIR/MacOS"
RESOURCES_DIR="$CONTENTS_DIR/Resources"
FRAMEWORKS_DIR="$CONTENTS_DIR/Frameworks"
SIGN_IDENTITY="${SIGN_IDENTITY:--}"

ICON_SRC="$GUI_ASSETS/NeoViolet.icon"
ICON_NAME="NeoViolet"
PRE_COMPILED="$GUI_ASSETS/pre-compiled"

# ── Bundle skeleton ────────────────────────────────────────────────────────
mkdir -p "$MACOS_DIR" "$RESOURCES_DIR" "$FRAMEWORKS_DIR"

for bin in neoviolet-gui neoviolet apecli; do
    cp "$INPUT_DIR/$bin" "$MACOS_DIR/"
done
cp "$LIBOPENMPT_DYLIB" "$FRAMEWORKS_DIR/libopenmpt.0.dylib"

cp "$PROJECT_ROOT/tools/neoviolet-gui/LICENSE" "$RESOURCES_DIR/LICENSE-GUI-MIT"
cp "$PROJECT_ROOT/tools/apecli/LICENSE"       "$RESOURCES_DIR/LICENSE-MIT"
cp "$PROJECT_ROOT/docs/ACKNOWLEDGEMENTS.md"       "$RESOURCES_DIR/ACKNOWLEDGEMENTS.md"

# ── Icon: compile (Xcode ≥ 26) else pre-compiled ──────────────────────────
XCODE_MAJOR=0
if xcrun xcodebuild -version &>/dev/null; then
    XCODE_MAJOR=$(xcrun xcodebuild -version | head -1 | awk '{print $2}' | cut -d. -f1)
fi

if [[ "$XCODE_MAJOR" -ge 26 ]] && xcrun actool "$ICON_SRC" \
    --compile "$RESOURCES_DIR" \
    --platform macosx \
    --target-device mac \
    --minimum-deployment-target "$MACOS_MIN" \
    --app-icon "$ICON_NAME" \
    --output-partial-info-plist "/dev/null" \
    --include-all-app-icons \
    --enable-on-demand-resources NO \
    --development-region en &>/dev/null; then
    echo "Icon: compiled (Xcode $XCODE_MAJOR)"
    [[ -f "$RESOURCES_DIR/$ICON_NAME.icns" ]] || cp "$PRE_COMPILED/NeoViolet.icns" "$RESOURCES_DIR/"
else
    echo "Icon: pre-compiled"
    cp "$PRE_COMPILED/Assets.car"    "$RESOURCES_DIR/"
    cp "$PRE_COMPILED/NeoViolet.icns" "$RESOURCES_DIR/"
fi

# ── Info.plist ─────────────────────────────────────────────────────────────
cat > "$CONTENTS_DIR/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>en</string>
  <key>CFBundleExecutable</key>
  <string>neoviolet-gui</string>
  <key>CFBundleGetInfoString</key>
  <string>$APP_NAME $VERSION</string>
  <key>CFBundleIconFile</key>
  <string>NeoViolet.icns</string>
  <key>CFBundleIconName</key>
  <string>$ICON_NAME</string>
  <key>CFBundleIdentifier</key>
  <string>$BUNDLE_ID</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>$APP_NAME</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>$VERSION</string>
  <key>CFBundleVersion</key>
  <string>$BUILD</string>
  <key>LSMinimumSystemVersion</key>
  <string>$MACOS_MIN</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>CFBundleDocumentTypes</key>
  <array>
    <dict>
      <key>CFBundleTypeName</key>
      <string>Audio File</string>
      <key>CFBundleTypeRole</key>
      <string>Viewer</string>
      <key>LSHandlerRank</key>
      <string>Alternate</string>
      <key>LSItemContentTypes</key>
      <array>
        <string>public.mp3</string>
        <string>org.xiph.flac</string>
        <string>com.microsoft.waveform-audio</string>
        <string>org.xiph.ogg-audio</string>
        <string>org.xiph.opus-audio</string>
        <string>public.mpeg-4-audio</string>
        <string>public.midi-audio</string>
        <string>com.apple.m4a-audio</string>
        <string>public.audio</string>
      </array>
    </dict>
    <dict>
      <key>CFBundleTypeName</key>
      <string>MPEG Audio Layer II</string>
      <key>CFBundleTypeRole</key>
      <string>Viewer</string>
      <key>LSHandlerRank</key>
      <string>Alternate</string>
      <key>CFBundleTypeExtensions</key>
      <array>
        <string>mp2</string>
      </array>
    </dict>
    <dict>
      <key>CFBundleTypeName</key>
      <string>Monkey's Audio</string>
      <key>CFBundleTypeRole</key>
      <string>Viewer</string>
      <key>LSHandlerRank</key>
      <string>Alternate</string>
      <key>CFBundleTypeExtensions</key>
      <array>
        <string>ape</string>
      </array>
    </dict>
    <dict>
      <key>CFBundleTypeName</key>
      <string>Tracker Module</string>
      <key>CFBundleTypeRole</key>
      <string>Viewer</string>
      <key>LSHandlerRank</key>
      <string>Alternate</string>
      <key>CFBundleTypeExtensions</key>
      <array>
        <string>mod</string>
        <string>xm</string>
        <string>it</string>
        <string>s3m</string>
      </array>
    </dict>
  </array>
  <!-- The animation sidecar states its own identity, so the system can name it
       instead of inventing a dynamic type from the extension. Declared, not
       claimed: a .nvaa is played with the track it sits beside, never on its
       own, so no document type entry points at it. -->
  <key>UTExportedTypeDeclarations</key>
  <array>
    <dict>
      <key>UTTypeIdentifier</key>
      <string>com.neoviolet.nvaa</string>
      <key>UTTypeDescription</key>
      <string>NeoViolet ASCII-style Animation</string>
      <key>UTTypeConformsTo</key>
      <array>
        <string>public.data</string>
      </array>
      <key>UTTypeTagSpecification</key>
      <dict>
        <key>public.filename-extension</key>
        <array>
          <string>nvaa</string>
        </array>
        <key>public.mime-type</key>
        <string>application/vnd.neoviolet.nvaa</string>
      </dict>
    </dict>
  </array>
</dict>
</plist>
EOF

# ── PkgInfo ────────────────────────────────────────────────────────────────
printf 'APPL????' > "$CONTENTS_DIR/PkgInfo"

# ── Code-sign ──────────────────────────────────────────────────────────────
if command -v codesign >/dev/null 2>&1; then
  codesign --force --sign "$SIGN_IDENTITY" "$FRAMEWORKS_DIR/libopenmpt.0.dylib" >/dev/null
  codesign --force --deep --sign "$SIGN_IDENTITY" "$APP_DIR" >/dev/null

  if codesign -d --entitlements :- "$APP_DIR" 2>/dev/null | grep -q "com.apple.security.app-sandbox"; then
    echo "error: app bundle is sandboxed; remove app sandbox entitlements before packaging" >&2
    exit 1
  fi
fi

if [[ -e "$FINAL_APP_DIR" ]]; then
    mv "$FINAL_APP_DIR" "$tmp/old"
fi
mv "$APP_DIR" "$FINAL_APP_DIR"
echo "$FINAL_APP_DIR"
