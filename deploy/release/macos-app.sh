#!/bin/sh
# Builds OpenSkydive.app and a .dmg that holds it, for this Mac's
# processor: the Console, Comm Head and the driver for one person's own
# computer, started by opening the app, which shows the page in a window
# of its own (macos-window.m).
#
#	sh deploy/release/macos-app.sh <version>
#
# The app holds the programs and the page laid out as the repo has them,
# so it starts through the quick start's own script. It is signed ad hoc:
# without a Developer ID a person must allow it by hand the first time,
# and macOS asks again for Accessibility and Screen Recording after an
# update.
set -eu

version=${1:?give the version}
root=$(cd "$(dirname "$0")/../.." && pwd)
arch=$(go env GOARCH)
out="$root/dist/$version"
app="$out/OpenSkydive.app"
res="$app/Contents/Resources"

[ -f "$root/web/dist/index.html" ] || { echo "build the page first: make web" >&2; exit 1; }
[ ! -e "$app" ] || { echo "$app is there already: move it away first" >&2; exit 1; }
mkdir -p "$app/Contents/MacOS" "$res/bin" "$res/web" "$res/agents" "$res/deploy/quickstart"

go build -trimpath -ldflags "-X main.version=$version" -o "$res/bin/" "$root/cmd/commhead" "$root/cmd/console" "$root/cmd/desktop-driver"
# clang and file name Intel's processor their own way.
[ "$arch" = amd64 ] && built=x86_64 || built=$arch
# gitagent goes beside Comm Head when one built for this processor is
# there (make gitagent); without it Comm Head runs the agent itself.
for agent in "$root/bin/gitagent-darwin-$arch" "$root/bin/gitagent"; do
	if [ -f "$agent" ] && file "$agent" | grep -q "$built"; then
		cp "$agent" "$res/bin/gitagent"
		break
	fi
done
cp -R "$root/web/dist" "$res/web/dist"
cp "$root/deploy/quickstart/quickstart.sh" "$res/deploy/quickstart/"
clang -fobjc-arc -O2 -arch "$built" -mmacosx-version-min=13.0 -framework Cocoa -framework WebKit \
	-o "$app/Contents/MacOS/OpenSkydive" "$root/deploy/release/macos-window.m"
python3 - "$root/agents/operator" >"$res/agents/operator.json" <<'PY'
import json, pathlib, sys
folder = pathlib.Path(sys.argv[1])
files = {name: (folder / name).read_text() for name in ("agent.yaml", "SOUL.md", "RULES.md")}
print(json.dumps({"model": "openai:gpt-5.5", "harness": "own", "files": files}))
PY

cat >"$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>OpenSkydive</string>
	<key>CFBundleIdentifier</key><string>run.openskydive.app</string>
	<key>CFBundleExecutable</key><string>OpenSkydive</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>$version</string>
	<key>LSMinimumSystemVersion</key><string>13.0</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
	<key>NSMicrophoneUsageDescription</key><string>OpenSkydive hears the tasks you speak.</string>
</dict>
</plist>
PLIST

codesign --force --deep --sign - "$app"

stage=$(mktemp -d)
cp -R "$app" "$stage/"
ln -s /Applications "$stage/Applications"
hdiutil create -quiet -volname OpenSkydive -srcfolder "$stage" -ov -format UDZO "$out/OpenSkydive-$version-$arch.dmg"
echo "$out/OpenSkydive-$version-$arch.dmg"
