#!/usr/bin/env bash
set -euo pipefail

V="${1:-}"
if ! echo "$V" | grep -qE '^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$'; then
	echo "Error: VERSION must match vX.Y.Z (e.g. make release VERSION=v0.4.2)" >&2
	exit 1
fi
if [ -n "$(git status --porcelain)" ]; then
	echo "Error: uncommitted changes in working tree:" >&2
	git status --porcelain >&2
	exit 1
fi
if git tag -l "$V" | grep -qx "$V"; then
	echo "Error: tag $V already exists locally." >&2
	exit 1
fi
if git ls-remote --exit-code --tags origin "refs/tags/$V" >/dev/null 2>&1; then
	echo "Error: tag $V already exists on origin." >&2
	exit 1
fi
BR=$(git branch --show-current | tr -d '[:space:]')
if [ -z "$BR" ]; then
	echo "Error: detached HEAD; checkout a branch first." >&2
	exit 1
fi
[ "$BR" = "main" ] || echo "Warning: releasing from $BR, not main."

read -r -p "Tag and push $V from $BR (y/n)? " ans
case "$ans" in
	y|Y|yes|YES|si|Si|SI) ;;
	*) echo "Cancelled."; exit 0 ;;
esac

git tag -a "$V" -m "$V"
trap 'echo "Git error; removing local tag $V"; git tag -d "$V" >/dev/null 2>&1 || true' ERR
git push origin "$BR"
git push origin "$V"
trap - ERR
echo "Tag $V pushed — GitHub Actions Release workflow will build and publish it."
