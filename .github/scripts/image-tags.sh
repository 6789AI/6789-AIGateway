#!/usr/bin/env bash
# Sourced by both GHCR workflows after resolving the source revision.
# Reserve six bytes for the per-platform "-amd64" / "-arm64" suffix.
VERSION="${RAW_TAG#v}"
if [[ ! "$VERSION" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,121}$ ]]; then
  echo "::error::Invalid Docker version tag" >&2
  exit 1
fi

lower_version=$(printf '%s' "$VERSION" | LC_ALL=C tr '[:upper:]' '[:lower:]')
if [[ "$lower_version" =~ -(amd64|arm64)$ ||
      "$lower_version" =~ ^build-[0-9]+$ ||
      "$lower_version" =~ ^(alpha-|beta-|rc-|preview-)?latest$ ]]; then
  echo "::error::Image aliases are reserved, choose a version tag" >&2
  exit 1
fi

# Require both a stable source and a numeric release. Unknown suffixes,
# previews and builds from feature branches cannot promote the stable alias.
ALIAS=preview-latest
if [[ "$lower_version" =~ (^|[._-])(alpha|beta|rc)([._-]|[0-9]|$) ]]; then
  ALIAS="${BASH_REMATCH[2]}-latest"
elif [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  if [[ "$ALLOW_LATEST" == true ]]; then
    ALIAS=latest
  elif (( ${#VERSION} <= 114 )); then
    # A numeric preview must not overwrite a published release version either.
    VERSION="$VERSION-preview"
  else
    echo "::error::Version too long for a preview tag" >&2
    exit 1
  fi
fi
