#!/bin/sh
# Builds MyFiles for Linux with MyGo's packager into bin/dist/linux-<arch>:
# the program (also copied to bin/myfiles), its desktop entry, and the
# packages: a .deb, an .rpm, a PKGBUILD, and an archive with install.sh,
# which installs it for the user in ~/.local. "./build.sh install" then
# runs that. build.ps1 is the same for Windows.
set -eu
cd "$(dirname "$0")"
export CGO_ENABLED=0
arch=$(go env GOARCH)
if [ ! -f third_party/mygo/go.mod ] || [ ! -f "internal/ghostty/libghostty-vt-linux-$arch.so" ]; then
	./tools/setup-mygo.sh
fi
(cd third_party/mygo && go run ./cmd/mygo build ../../cmd/myfiles)
dist=bin/dist/linux-$arch
cp "$dist/myfiles" bin/myfiles
ls -lh bin/myfiles | awk '{print $9, $5}'
if [ "${1:-}" = install ]; then
	sh "$dist/install.sh" "$(ls -t "$dist"/myfiles-*-linux-"$arch".tar.gz | head -1)"
fi
