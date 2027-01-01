#!/bin/sh
# Builds the archives of a release into dist/. The version is the tag of the
# current commit: Go reads it from git and puts it in the command.
set -eu
cd "$(dirname "$0")"

tag=$(git describe --tags --exact-match --match 'v*') || {
	echo "error: this commit has no version tag. Create one first: git tag v0.1.0" >&2
	exit 1
}
[ -f LICENSE ] || {
	echo "error: there is no LICENSE, and the archives must include it" >&2
	exit 1
}
rm -rf dist
mkdir dist

for platform in darwin-amd64 darwin-arm64 linux-amd64 linux-arm64; do
	export GOOS="${platform%-*}" GOARCH="${platform#*-}" CGO_ENABLED=0
	name="mem1-${tag#v}-$platform"
	mkdir "dist/$name"
	go build -trimpath -ldflags "-s -w" -o "dist/$name/m1" ./cmd/m1
	go version -m "dist/$name/m1" | grep -q "^	mod	.*	$tag	" || {
		echo "error: the command does not say it is $tag. Commit or undo your changes and try again" >&2
		exit 1
	}
	cp LICENSE README.md "dist/$name"

	# The licenses of what is compiled into the command ask to go with it.
	{
		echo "== Go"
		cat "$(go env GOROOT)/LICENSE"
		go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/m1 |
			sort -u | while read -r path version dir; do
			for file in "$dir"/LICENSE*; do
				printf '\n== %s %s, %s\n' "$path" "$version" "${file##*/}"
				cat "$file"
			done
		done
	} >"dist/$name/THIRD_PARTY_LICENSES"

	tar -C dist -czf "dist/$name.tar.gz" "$name"
	rm -r "dist/${name:?}"
done

cd dist
sha256sum ./*.tar.gz | sed 's| \./| |' >SHA256SUMS
