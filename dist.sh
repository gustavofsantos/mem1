#!/bin/sh
# Builds the archives of the current commit into dist/. Go takes the version from
# git: the tag v0.1.0, or for a commit without one, 0.1.1-0.<date>-<commit>.
set -eu
cd "$(dirname "$0")"

rm -rf dist
mkdir dist

for platform in darwin-amd64 darwin-arm64 linux-amd64 linux-arm64; do
	export GOOS="${platform%-*}" GOARCH="${platform#*-}" CGO_ENABLED=0
	go build -trimpath -ldflags "-s -w" -o dist/m1 ./cmd/m1
	version=$(go version -m dist/m1 | awk '$1 == "mod" { print substr($3, 2) }')
	case $version in
	*+dirty)
		echo "error: there are changes that are not in a commit. Commit or undo them and try again" >&2
		exit 1
		;;
	esac
	name="mem1-$version-$platform"
	mkdir "dist/$name"
	mv dist/m1 "dist/$name"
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
