#!/usr/bin/env bash
# Offline regression checks for both GHCR workflows.
set -euo pipefail
cd "$(dirname "$0")"

expect_tags() (
  RAW_TAG="$1"
  ALLOW_LATEST="$2"
  source ./image-tags.sh
  if [[ "$VERSION" != "$3" || "$ALIAS" != "$4" ]]; then
    printf 'Unexpected tags for %s (%s): %s %s\n' "$1" "$2" "$VERSION" "$ALIAS" >&2
    exit 1
  fi
)

expect_tags v1.0.0-rc.23 true 1.0.0-rc.23 rc-latest
expect_tags 1.0.0-RC53 false 1.0.0-RC53 rc-latest
expect_tags 1.0.0-alpha.2 true 1.0.0-alpha.2 alpha-latest
expect_tags 1.0.0-beta2 true 1.0.0-beta2 beta-latest
expect_tags v1.2.3 true 1.2.3 latest
expect_tags v1.2.3 false 1.2.3-preview preview-latest
expect_tags nightly true nightly preview-latest
expect_tags v1.2.3-unstable true 1.2.3-unstable preview-latest

for tag in '' v latest vlatest 1.2.3-amd64 v1.2.3-ARM64 build-234 build-123-arm64 latest-amd64 rc-latest alpha-latest beta-latest preview-latest 'bad/tag' '-bad' "$(printf '%0123d' 0)"; do
  if RAW_TAG="$tag" ALLOW_LATEST=true bash ./image-tags.sh 2>/dev/null; then
    echo "Accepted invalid or reserved tag: $tag" >&2
    exit 1
  fi
done
