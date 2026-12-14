#!/usr/bin/env bash
set -euo pipefail

: "${PUBLISH_SOURCE:?Required build output directory}"
: "${PUBLISH_HOST:?Required SSH destination}"
: "${PUBLISH_IDENTITY:?Required SSH identity file}"
: "${PUBLISH_ROOT:?Required remote site directory}"
: "${PUBLISH_KEEP:?Required release retention count}"

[[ "$PUBLISH_SOURCE" = /* && -d "$PUBLISH_SOURCE" && -f "$PUBLISH_SOURCE/index.html" ]]
[[ "$PUBLISH_IDENTITY" = /* && -f "$PUBLISH_IDENTITY" ]]
[[ "$PUBLISH_HOST" =~ ^[a-zA-Z0-9_.-]+@[a-zA-Z0-9_.-]+$ ]]
[[ "$PUBLISH_ROOT" =~ ^/[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)+$ ]]
[[ "$PUBLISH_KEEP" =~ ^[1-9][0-9]{0,3}$ ]]

ssh_options=(-i "$PUBLISH_IDENTITY" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes)
remote() { ssh "${ssh_options[@]}" "$PUBLISH_HOST" "$@"; }
release="static-$(date -u +%Y%m%dT%H%M%S)-$(openssl rand -hex 8)"
remote "test -d '$PUBLISH_ROOT' && mkdir '$PUBLISH_ROOT/$release' && mkdir '$PUBLISH_ROOT/$release/public'"
printf -v transport '%q ' ssh "${ssh_options[@]}"
rsync -rt --chmod=D755,F644 -e "$transport" -- "$PUBLISH_SOURCE/" "$PUBLISH_HOST:$PUBLISH_ROOT/$release/public/"
remote bash -s -- "$PUBLISH_ROOT" "$release" "$PUBLISH_KEEP" <<'REMOTE'
set -euo pipefail
root=$1
release=$2
keep=$3
cd "$root"
exec 9>.static-publish.lock
flock -x 9
test -f "$release/public/index.html"
test -L current
ln -s "$root/$release" ".current-$release"
mv -Tf ".current-$release" current
# Only prune releases created by this publisher and already activated.
touch "$release/.published"
count=1
while IFS= read -r old; do
    [[ "$old" =~ ^static-[0-9]{8}T[0-9]{6}-[a-f0-9]{16}$ ]] || continue
    [[ "$old" != "$release" && -d "$old" && ! -L "$old" && -f "$old/.published" ]] || continue
    if (( count < keep )); then
        count=$((count+1))
    else
        rm -rf -- "$old"
    fi
done < <(printf '%s\n' static-* | sort -r)
REMOTE
