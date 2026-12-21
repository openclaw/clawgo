#!/usr/bin/env bash
set -euo pipefail

version="$GITHUB_REF_NAME"
if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch ]]; then
  version=$(jq -er '.inputs.version' "$GITHUB_EVENT_PATH")
fi

GOTOOLCHAIN=$(awk '$1 == "toolchain" {print $2}' go.mod)
export GOTOOLCHAIN CGO_ENABLED=0
go test ./...

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
for arch in amd64 arm64; do
  GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -o "$out/clawgo-linux-$arch" ./cmd/clawgo
done
python3 scripts/smoke.py "$out/clawgo-linux-amd64" "$version"
tar --mtime=@0 --owner=0 --group=0 -czf "$RELEASE_ASSET_PATH" LICENSE README.md \
  -C "$out" clawgo-linux-amd64 clawgo-linux-arm64
