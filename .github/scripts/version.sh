#!/usr/bin/env bash
# Prints the version from tag.yml and fails when it is not vMAJOR.MINOR.PATCH or when that tag already exists.
set -euo pipefail
v=$(sed -n 's/^version:[[:space:]]*["'\'']\{0,1\}\([^"'\'' ]*\)["'\'']\{0,1\}[[:space:]]*$/\1/p' tag.yml | head -1)
if ! [[ $v =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	echo "tag.yml: version must look like v1.2.3 (got '${v}')" >&2
	exit 1
fi
git fetch --tags --quiet origin
if git rev-parse -q --verify "refs/tags/$v" >/dev/null; then
	echo "tag $v already exists: raise the version in tag.yml" >&2
	exit 1
fi
echo "$v"
