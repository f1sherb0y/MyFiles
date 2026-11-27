#!/bin/sh
# Fetches what MyFiles builds against and does not keep in its repository:
#
#   - MyGo, at the commit MyFiles uses, into third_party/mygo, with
#     MyFiles's changes applied to it (patches/mygo.patch); go.mod points
#     at the result;
#   - the terminal's emulator, Ghostty's libghostty-vt, into
#     internal/ghostty, where the program embeds it from: the build MyGo's
#     terminal plugin names, checked against the hash it names.
#
# Run once after cloning, and again when either changes; what is there
# already is left. tools/setup-mygo.ps1 is the same for Windows.
set -eu
commit=d40e0b7a66d1f7d40ab437861b506afd38f1519c
root=$(cd "$(dirname "$0")/.." && pwd)
dir=$root/third_party/mygo
if [ -f "$dir/go.mod" ]; then
	echo "third_party/mygo is there already; delete it to fetch it again."
else
	mkdir -p "$dir"
	git -C "$dir" init -q
	git -C "$dir" remote add origin https://github.com/egoist/mygo.git
	git -C "$dir" fetch -q --depth 1 origin "$commit"
	git -C "$dir" checkout -q FETCH_HEAD
	git -C "$dir" apply "$root/patches/mygo.patch"
	echo "MyGo $(echo $commit | cut -c1-7) with MyFiles's patch is in third_party/mygo."
fi

case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) echo "no libghostty-vt is built for $(uname -m): the terminal is left out" >&2; exit 0 ;;
esac
arch=${GOARCH:-$arch}
manifest=$dir/plugins/terminal/mygo-plugin.json
# The entry of this system: its name, hash and address, in any order.
entry=$(tr -d '\n' <"$manifest" | sed -n "s/.*\"linux-$arch\"[^{]*{\([^}]*\)}.*/\1/p")
field() { echo "$entry" | sed -n "s/.*\"$1\"[^\"]*\"\([^\"]*\)\".*/\1/p"; }
sum=$(field sha256)
url=$(field url)
name=$(field name)
[ -n "$sum" ] && [ -n "$url" ] || { echo "the terminal plugin names no libghostty-vt for linux-$arch" >&2; exit 1; }
lib=$root/internal/ghostty/libghostty-vt-linux-$arch.so
is() { [ -f "$1" ] && [ "$(sha256sum "$1" | cut -d' ' -f1)" = "$sum" ]; }
if is "$lib"; then
	echo "internal/ghostty has libghostty-vt already."
	exit 0
fi
# MyGo's own tools keep the builds they fetched here.
cached=${XDG_CACHE_HOME:-$HOME/.cache}/mygo/natives/$sum/$name
if is "$cached"; then
	cp "$cached" "$lib"
else
	curl -fsSL -o "$lib" "$url"
fi
if ! is "$lib"; then
	rm -f "$lib"
	echo "libghostty-vt from $url is not the build the terminal plugin names ($sum)" >&2
	exit 1
fi
echo "libghostty-vt $(echo $sum | cut -c1-12) is in internal/ghostty."
