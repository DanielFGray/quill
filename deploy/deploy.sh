#!/bin/sh
# Caddy serves current for each request, so two renames through current.old
# create a 404 window. Rename one temporary symlink over current in one operation.
set -eu

fail() {
	printf 'deploy: %s\n' "$*" >&2
	exit 1
}

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
repo_dir=$(CDPATH='' cd -- "$script_dir/.." && pwd -P)
# DEPLOY_DIR is this checkout: it lives in the operator's home, so it is never what
# Caddy serves. PUBLISH_DIR is where the built site goes, and it must be readable by
# the web server's user, which on a box with a private home directory means /srv.
deploy_dir=${DEPLOY_DIR:-}
[ -n "$deploy_dir" ] || fail 'set DEPLOY_DIR to this checkout.'
[ -d "$deploy_dir" ] || fail "DEPLOY_DIR does not exist: $deploy_dir"
deploy_dir=$(CDPATH='' cd -- "$deploy_dir" && pwd -P)
[ "$deploy_dir" != / ] || fail 'DEPLOY_DIR cannot be the filesystem root.'

publish_dir=${PUBLISH_DIR:-}
[ -n "$publish_dir" ] || fail 'set PUBLISH_DIR to the directory Caddy serves from.'
mkdir -p -- "$publish_dir" || fail "cannot create PUBLISH_DIR: $publish_dir"
publish_dir=$(CDPATH='' cd -- "$publish_dir" && pwd -P)
[ "$publish_dir" != / ] || fail 'PUBLISH_DIR cannot be the filesystem root.'
case "$publish_dir/" in
	"$repo_dir/"* | "$deploy_dir/"*)
		fail "PUBLISH_DIR cannot be the checkout or a directory inside it: $publish_dir"
		;;
esac

if [ "${DEPLOY_DRY_RUN:-0}" = 1 ]; then
	printf 'DRY RUN: would build %s and publish into %s.\n' "$repo_dir" "$publish_dir"
	printf '%s\n' 'DRY RUN: no build, symlink swap, health check, or pruning was performed.'
	exit 0
fi

command -v go >/dev/null 2>&1 || fail 'Go is missing; install Go 1.27 or newer on the VPS.'
command -v bun >/dev/null 2>&1 || fail 'Bun is missing; install Bun on the VPS.'
command -v curl >/dev/null 2>&1 || fail 'curl is missing; install curl on the VPS.'

revision=$(git -C "$repo_dir" rev-parse HEAD) || fail 'cannot read the checkout revision.'
case "$revision" in
	*[!0-9a-f]*|'') fail "invalid checkout revision: $revision" ;;
esac

releases="$publish_dir/releases"
# Caddy reads through its own user, which cannot traverse a private home directory,
# so the published tree is world-readable rather than group-readable.
umask 022
mkdir -p -- "$releases"
chmod 0755 "$publish_dir" "$releases" || fail "cannot make $publish_dir readable by the web server."
staging=$(mktemp -d "$releases/.build-$revision.XXXXXX") || fail "cannot create a staging release under $releases."
chmod 0755 "$staging" || fail "cannot make staging release readable by the web server: $staging."
cleanup() {
	if [ -n "${staging:-}" ] && [ -d "$staging" ]; then
		rm -rf -- "$staging"
	fi
	if [ -n "${health_index:-}" ] && [ -f "$health_index" ]; then
		rm -f -- "$health_index"
	fi
	if [ -n "${asset_list:-}" ] && [ -f "$asset_list" ]; then
		rm -f -- "$asset_list"
	fi
	if [ -n "${link_tmp:-}" ] && [ -L "$link_tmp" ]; then
		rm -f -- "$link_tmp"
	fi
	for scratch in "${health_index:-}" "${asset_list:-}"; do
		if [ -n "$scratch" ] && [ -f "$scratch" ]; then
			rm -f -- "$scratch"
		fi
	done
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

printf 'Building revision %s with Go and Bun.\n' "$revision"
if ! (cd "$repo_dir/playground" && bun install --frozen-lockfile && bun run build); then
	fail "playground build failed for revision $revision; the current site was not changed."
fi
[ -f "$repo_dir/playground/dist/index.html" ] || fail 'playground build completed without playground/dist/index.html.'
cp -R "$repo_dir/playground/dist/." "$staging/" || fail 'could not copy playground/dist into the staging release.'

release="$releases/$revision"
if [ -e "$release" ]; then
	if [ ! -f "$release/index.html" ]; then
		fail "release $release already exists without index.html; current was not changed."
	fi
	rm -rf -- "$staging"
	staging=
else
	mv -- "$staging" "$release" || fail "could not publish release $release."
	staging=
fi

old_target=
old_index=
if [ -L "$publish_dir/current" ]; then
	old_target=$(readlink "$publish_dir/current")
	old_release=$(CDPATH='' cd -P -- "$publish_dir/current" && pwd -P) || fail 'current points to a missing release.'
	old_index="$old_release/index.html"
elif [ -e "$publish_dir/current" ]; then
	fail "$publish_dir/current exists and is not a symlink."
fi
link_tmp="$publish_dir/current.tmp"
ln -sfn "releases/$revision" "$link_tmp" || fail 'could not create the temporary current symlink.'
mv -Tf "$link_tmp" "$publish_dir/current" || fail 'atomic rename of current symlink failed.'
link_tmp=

health_url=${DEPLOY_HEALTH_URL:-https://quill.dfg.rocks/}
printf 'Checking %s after activating %s.\n' "$health_url" "$revision"

# A single curl failure can be a transient DNS or Caddy delay, so retry before rollback.
# A successful curl can still return the old page, so require the new index and one of its
# hashed asset references to match files in this release and differ from the old index.
health_index="$publish_dir/.health-index.$revision.$$"
asset_list="$publish_dir/.health-assets.$revision.$$"
health_passed=0
attempt=1
while [ "$attempt" -le 3 ]; do
	if curl --fail --silent --show-error --location --max-time 20 --output "$health_index" "$health_url"; then
		if cmp -s "$health_index" "$release/index.html" &&
			grep -Eo '/assets/[^" ]+' "$release/index.html" > "$asset_list" && [ -s "$asset_list" ]; then
			has_new_asset=0
			all_assets_exist=1
			while IFS= read -r asset_url; do
				asset_path=${asset_url#/}
				if [ ! -f "$release/$asset_path" ]; then
					all_assets_exist=0
				fi
				if [ -z "$old_index" ] || ! grep -Fq -- "$asset_url" "$old_index"; then
					has_new_asset=1
				fi
			done < "$asset_list"
			if [ "$all_assets_exist" -eq 1 ] && [ "$has_new_asset" -eq 1 ]; then
				health_passed=1
				break
			fi
		fi
	fi
	if [ "$attempt" -lt 3 ]; then
		printf 'Health check attempt %s did not prove the new release; retrying in 2 seconds.\n' "$attempt" >&2
		sleep 2
	fi
	attempt=$((attempt + 1))
done

if [ "$health_passed" -ne 1 ]; then
	if [ -n "$old_target" ]; then
		rollback_tmp="$publish_dir/current.rollback"
		if ! ln -sfn "$old_target" "$rollback_tmp" || ! mv -Tf "$rollback_tmp" "$publish_dir/current"; then
			fail "health check failed and rollback to $old_target failed; inspect current immediately."
		fi
		fail "health check failed after three attempts for revision $revision; restored current to $old_target."
	fi
	fail "health check failed after three attempts for first release $revision; inspect Caddy, DNS, and the served files."
fi

printf 'Health check proved revision %s is being served.\n' "$revision"
current_target="releases/$revision"
find "$releases" -mindepth 1 -maxdepth 1 -type d -name '[0-9a-f]*' -printf '%T@\t%p\n' |
	sort -rn |
	awk -F '\t' 'NR > 5 { print $2 }' |
	while IFS= read -r old_release; do
		[ -n "$old_release" ] || continue
		[ "$old_release" = "$releases/$revision" ] || rm -rf -- "$old_release"
	done
printf 'Pruned old releases; retained up to five releases and %s.\n' "$current_target"
