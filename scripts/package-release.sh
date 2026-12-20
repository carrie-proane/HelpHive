#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 || ! "$1" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo 'Usage: bash scripts/package-release.sh v<major>.<minor>.<patch> <output-directory>' >&2
    exit 1
fi

version=$1
mkdir -p "$2"
output_dir=$(cd "$2" && pwd)
repo_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
image="ghcr.io/carrie-proane/helphive:$version"
bundle="HelpHive-$version-linux-amd64"
work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT
bundle_dir="$work_dir/$bundle"
mkdir -p "$bundle_dir"

# Build the exact checked-out source and include the resulting image in the bundle.
docker build --platform linux/amd64 \
    --file "$repo_dir/backend/Dockerfile" \
    --tag "$image" \
    --label "org.opencontainers.image.source=https://github.com/carrie-proane/HelpHive" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$(git -C "$repo_dir" rev-parse HEAD)" \
    "$repo_dir"

docker image save "$image" | gzip -1 > "$bundle_dir/helphive-image.tar.gz"
printf '%s\n' "$image" > "$bundle_dir/helphive-image.txt"
cp "$repo_dir/Makefile" "$repo_dir/.env.example" "$repo_dir/docker-compose.yml" "$bundle_dir/"
cp "$repo_dir/release/README.md" "$bundle_dir/README.md"

# Use the existing Compose configuration with a release-only image override.
cat > "$bundle_dir/docker-compose.override.yml" <<COMPOSE
services:
  backend:
    build: !reset null
    image: $image
    platform: linux/amd64
    pull_policy: never
    ports: !override
      - '127.0.0.1:3000:8080'
  postgres:
    ports: !reset []
  redis:
    ports: !reset []
COMPOSE

# The image archive is already compressed, so use a fast compression level.
tar -C "$work_dir" -cf - "$bundle" | gzip -1 > "$output_dir/$bundle.tar.gz"
printf 'Created %s\n' "$output_dir/$bundle.tar.gz"
