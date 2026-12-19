#!/bin/sh
# Builds PersonaMac.app from this package: the executable, the Loom shader bundle (Loom_LoomUI.bundle, with its
# compiled default.metallib) and the screen profile (PersonaMac_PersonaMacLoom.bundle) go into Contents, and the
# app is signed ad hoc unless PERSONA_MAC_SIGN_IDENTITY names a certificate.
#   PERSONA_MAC_APP_ID      bundle identifier (default com.example.persona.mac)
#   PERSONA_MAC_CONFIG      debug or release (default release)
#   PERSONA_MAC_OUT         output folder (default .build/app)
set -eu
cd "$(dirname "$0")/.."
config="${PERSONA_MAC_CONFIG:-release}"
app_id="${PERSONA_MAC_APP_ID:-com.example.persona.mac}"
out="${PERSONA_MAC_OUT:-.build/app}"
swift build -c "$config" --product PersonaMac
bin="$(swift build -c "$config" --show-bin-path)"
app="$out/PersonaMac.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin/PersonaMac" "$app/Contents/MacOS/PersonaMac"
for bundle in Loom_LoomUI.bundle PersonaMac_PersonaMacLoom.bundle; do
    test -d "$bin/$bundle" || { echo "missing $bundle in $bin" >&2; exit 1; }
    cp -R "$bin/$bundle" "$app/Contents/Resources/$bundle"
done
test -f "$app/Contents/Resources/Loom_LoomUI.bundle/Contents/Resources/default.metallib" ||
    { echo "Loom_LoomUI.bundle has no default.metallib: install the Metal toolchain (xcodebuild -downloadComponent MetalToolchain)" >&2; exit 1; }
version="$(git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//' || true)"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleExecutable</key><string>PersonaMac</string>
    <key>CFBundleIdentifier</key><string>$app_id</string>
    <key>CFBundleName</key><string>Persona</string>
    <key>CFBundleDisplayName</key><string>Persona</string>
    <key>CFBundlePackageType</key><string>APPL</string>
    <key>CFBundleShortVersionString</key><string>${version:-0.0.0}</string>
    <key>CFBundleVersion</key><string>${version:-0.0.0}</string>
    <key>CFBundleDevelopmentRegion</key><string>en</string>
    <key>CFBundleLocalizations</key><array><string>en</string><string>zh-Hans</string><string>ja</string></array>
    <key>LSMinimumSystemVersion</key><string>15.0</string>
    <key>LSApplicationCategoryType</key><string>public.app-category.productivity</string>
    <key>NSHighResolutionCapable</key><true/>
    <key>NSPrincipalClass</key><string>NSApplication</string>
    <key>NSMicrophoneUsageDescription</key><string>Persona listens while you hold the dictation key and turns your speech into text on this Mac.</string>
    <key>NSSpeechRecognitionUsageDescription</key><string>Persona recognizes your dictation on this Mac. Nothing is sent to your hub.</string>
    <key>CFBundleURLTypes</key>
    <array><dict>
        <key>CFBundleURLName</key><string>Persona</string>
        <key>CFBundleURLSchemes</key><array><string>persona</string></array>
    </dict></array>
</dict>
</plist>
PLIST
codesign --force --deep --sign "${PERSONA_MAC_SIGN_IDENTITY:--}" "$app"
codesign --verify --deep --strict "$app"
echo "$app"
