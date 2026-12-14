#!/bin/sh
# Builds the files of a release into dist/. Usage: ./build-release.sh v1.2.3
set -eu
version=$1
cd "$(dirname "$0")"
rm -rf dist
mkdir dist
export CGO_ENABLED=0
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do
  GOOS=${target%/*} GOARCH=${target#*/}
  export GOOS GOARCH
  out=dist/bomradar
  [ "$GOOS" = windows ] && out=$out.exe
  go build -trimpath -ldflags "-s -X main.version=$version" -o "$out" .
  tar -C dist -czf "dist/bomradar_${version}_${GOOS}_$GOARCH.tar.gz" "${out#dist/}"
  rm "$out"
done
cd dist
sha256sum -- *.tar.gz > checksums.txt
