#!/bin/sh
# Builds the computers' packages: one archive for each system and
# processor named, each holding Comm Head, the desktop driver, gitagent
# when there is one for it, the install, start and uninstall scripts, and
# SHA256SUMS of them all.
#
# Run it from the repository, usually through make, which passes the
# version from git describe and every system:
#
#   make release
#   make release RELEASE_TARGETS="windows/amd64 darwin/arm64"
#   sh deploy/release/release.sh v0.4.0 windows/amd64 linux/amd64
#
# It writes, in dist/<version>/:
#
#   openskydive-v0.4.0-windows-amd64.zip     (zip on Windows)
#   openskydive-v0.4.0-darwin-arm64.tar.gz   (tar.gz elsewhere)
#   SHA256SUMS                                      (of the archives)
#
# gitagent is Rust and is not built here. It is taken from
# bin/gitagent-<system>-<processor> (bin/gitagent-windows-amd64.exe), as
# copied from CI's build, or for this machine's own system from
# bin/gitagent, as make gitagent builds it. A package without it plays
# recorded workflows only.
#
# The macOS driver uses cgo, so a macOS package is built on a Mac.
set -eu

# The version, then the targets.
version=$1
shift
root=$(cd "$(dirname "$0")/../.." && pwd)
out=$root/dist/$version
mkdir -p "$out"

# sums writes the SHA-256 of each file named, as sha256sum does, with the
# tool the system has: sha256sum on Linux, shasum on macOS.
sums() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  else
    shasum -a 256 "$@"
  fi
}

# One package per target, built in dist/<version>/<name>/, archived, and
# the folder removed.
for target in "$@"; do
  # The target's names: "windows/amd64" gives os=windows, arch=amd64.
  # Windows takes .exe and the .ps1 scripts; macOS needs cgo.
  os=${target%/*}
  arch=${target#*/}
  name=openskydive-$version-$os-$arch
  dir=$out/$name
  rm -rf "$dir"
  mkdir -p "$dir"
  exe=""
  scripts="install.sh start.sh uninstall.sh"
  if [ "$os" = windows ]; then
    exe=.exe
    scripts="install.ps1 start.ps1 uninstall.ps1"
  fi
  cgo=0
  if [ "$os" = darwin ]; then
    cgo=1
  fi
  # Comm Head and the driver, stamped with the version.
  for program in commhead desktop-driver; do
    (cd "$root" && GOOS=$os GOARCH=$arch CGO_ENABLED=$cgo \
      go build -trimpath -ldflags "-X main.version=$version" -o "$dir/$program$exe" "./cmd/$program")
  done
  # gitagent: the target's own build, else this machine's for its own
  # target, else none (with a warning).
  gitagent=$root/bin/gitagent-$os-$arch$exe
  if [ ! -f "$gitagent" ] && [ "$target" = "$(go env GOOS)/$(go env GOARCH)" ]; then
    gitagent=$root/bin/gitagent$exe
  fi
  if [ -f "$gitagent" ]; then
    cp "$gitagent" "$dir/gitagent$exe"
  else
    echo "release: no $gitagent: the $os/$arch package plays as recorded only" >&2
  fi
  # The scripts and the browser extension, then SHA256SUMS of every file
  # in the package, the extension's among them, which the install checks
  # before it changes anything.
  for script in $scripts; do
    cp "$root/deploy/release/$script" "$dir/"
  done
  chmod 755 "$dir"/*
  mkdir -p "$dir/extension"
  cp "$root"/extension/*.json "$root"/extension/*.js "$dir/extension/"
  chmod 644 "$dir"/extension/*
  #
  # set lists the files before SHA256SUMS exists: a glob inside the
  # pipeline could run after the redirect made the file, and list
  # SHA256SUMS itself, empty, which every install then refuses.
  (cd "$dir" && set -- * extension/* && sums -- "$@" 2>/dev/null | grep -v ' extension$' >SHA256SUMS)
  # The archive. A Mac's own file attributes stay out of it: other systems
  # warn of them.
  rm -f "$out/$name.zip" "$out/$name.tar.gz"
  if [ "$os" = windows ]; then
    (cd "$out" && zip -qrX "$name.zip" "$name")
  else
    COPYFILE_DISABLE=1 tar --no-xattrs -czf "$out/$name.tar.gz" -C "$out" "$name"
  fi
  rm -rf "$dir"
  echo "release: $out/$name"
done

# SHA256SUMS of the archives, for whoever downloads one.
(cd "$out" && sums -- openskydive-* >SHA256SUMS)
