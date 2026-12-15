#!/bin/sh
# Builds gitagent, the agent harness Comm Head starts on each computer, from
# its pinned source with our patches applied (every *.patch beside this
# script: windows.patch so it runs on Windows, pictures.patch so a tool's
# picture reaches the model, offered.patch so only a tool offered to the
# model runs), and copies the binary to bin/gitagent
# (bin/gitagent.exe on Windows). Needs git and cargo; the source names its
# Rust version in its rust-toolchain.toml.
#
# Run it from the repository, for this machine, or with a Rust target to
# build for another processor:
#
#   make gitagent
#   sh deploy/gitagent/build.sh
#   sh deploy/gitagent/build.sh x86_64-apple-darwin
#
# For a package, copy the result to bin/gitagent-<system>-<processor>
# (bin/gitagent-windows-amd64.exe), where release.sh looks. CI builds the
# three systems' (.github/workflows/gitagent.yml).
set -eu

# The source: the gitagent repository at tag v3.0.0.
url=https://github.com/open-gitagent/gitagent.git
# Tag v3.0.0. A tag can be moved, so the build is pinned to the commit.
commit=6665a8577ad1777c005fde8017bc12d384f282f4

root=$(cd "$(dirname "$0")/../.." && pwd)
src=$root/bin/gitagent-src

# Fetching by the commit's id is the check that the source is exactly that
# commit: git verifies every object it receives against its id.
#
# Each run checks the commit out again, which drops the patches an earlier
# run applied; target/ stays, so a rebuild is quick. The patches touch
# files, or parts of a file, of their own, so their order does not matter.
git init -q "$src"
git -C "$src" fetch -q --depth 1 "$url" "$commit"
git -C "$src" checkout -q --force --detach FETCH_HEAD
for patch in "$root"/deploy/gitagent/*.patch; do
  git -C "$src" apply <"$patch"
done

# Build. With a target, cargo puts the build in target/<target>/release.
# --locked keeps the source's own Cargo.lock.
out=$src/target/release
if [ $# -gt 0 ]; then
  out=$src/target/$1/release
  set -- --target "$1"
fi
(cd "$src" && cargo build --release --locked -p gitagent-cli "$@")

# Copy the binary into bin/, beside the old one and renamed over it: a Mac
# kills a program copied over another in place, as its file keeps the old
# code's signature.
exe=gitagent
if [ -f "$out/gitagent.exe" ]; then exe=gitagent.exe; fi
cp "$out/$exe" "$root/bin/$exe.next"
mv -f "$root/bin/$exe.next" "$root/bin/$exe"
echo "built bin/$exe"
