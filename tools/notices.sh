#!/bin/sh
# Prints the licences of everything built into brugo-tui, on any of its platforms, and into the
# Windows desktop app: Go itself,
# the Go modules and the bundled JavaScript. A module without a licence file is an error.
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0

list=$(mktemp)
trap 'rm -f "$list"' EXIT
for t in linux/amd64 linux/arm64 windows/amd64 darwin/arm64 darwin/amd64; do
	GOOS=${t%/*} GOARCH=${t#*/} go list -deps \
		-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/brugo-tui >>"$list"
done
GOOS=windows GOARCH=amd64 go list -C gui -deps \
	-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . >>"$list"

section() {
	printf '%s\n%s\n\n' '==============================================================================' "$1"
}

printf 'brugo includes the software below, each under its own licence.\n\n'
section "The Go standard library and runtime"
# Some distributions keep Go's licence one level above GOROOT.
root=$(go env GOROOT)
if [ -f "$root/LICENSE" ]; then cat "$root/LICENSE"; else cat "$root/../LICENSE"; fi
echo

sort -u "$list" | while read -r module version dir; do
	[ -n "$module" ] || continue
	section "$module $version"
	found=
	for f in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE* "$dir"/PATENTS; do
		[ -f "$f" ] || continue
		cat "$f"
		echo
		case ${f##*/} in LICEN* | COPYING*) found=1 ;; esac
	done
	if [ -z "$found" ]; then
		echo "no licence file in $module" >&2
		exit 1
	fi
done

cat internal/convert/LICENSES-bundled.txt
