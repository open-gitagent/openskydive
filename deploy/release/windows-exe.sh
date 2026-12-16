#!/bin/sh
# Builds OpenSkydive for one Windows computer as one file a person
# downloads and opens: the Console, Comm Head, the driver and the page
# inside one program (cmd/openskydive).
#
#	sh deploy/release/windows-exe.sh <version> <amd64|arm64>
#
# It is not signed: Windows warns before it runs one, and blocks it where
# Smart App Control is on, until it is signed with a certificate.
set -eu

version=${1:?give the version}
arch=${2:?give the processor: amd64 or arm64}
root=$(cd "$(dirname "$0")/../.." && pwd)
payload="$root/cmd/openskydive/payload"
out="$root/dist/$version"

[ -f "$root/web/dist/index.html" ] || { echo "build the page first: make web" >&2; exit 1; }
[ ! -e "$payload/bin" ] || { echo "$payload holds a staged build: remove what is in it but README.txt" >&2; exit 1; }
mkdir -p "$out" "$payload/bin" "$payload/web" "$payload/agents" "$payload/deploy/quickstart"
flags="-X main.version=$version"

GOOS=windows GOARCH="$arch" go build -trimpath -ldflags "$flags" -o "$payload/bin/" "$root/cmd/commhead" "$root/cmd/console" "$root/cmd/desktop-driver"
cp -R "$root/web/dist" "$payload/web/dist"
cp -R "$root/agents/operator" "$payload/agents/operator"
cp "$root/deploy/quickstart/quickstart.ps1" "$payload/deploy/quickstart/"
cp "$root/deploy/release/windows-launch.ps1" "$payload/launch.ps1"

GOOS=windows GOARCH="$arch" go build -trimpath -ldflags "$flags" -o "$out/OpenSkydive-$version-$arch.exe" "$root/cmd/openskydive"

# The staged copy is taken out again, so the next build of the repo holds
# none of it.
for staged in bin web agents deploy launch.ps1; do
	rm -r "${payload:?}/$staged"
done
echo "$out/OpenSkydive-$version-$arch.exe"
