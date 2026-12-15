#!/usr/bin/env bash
set -euo pipefail

: "${PUBLISH_SOURCE:?Required build output directory}"
: "${PUBLISH_HOST:?Required SSH destination}"
: "${PUBLISH_IDENTITY:?Required SSH identity file}"
: "${PUBLISH_ROOT:?Required remote site directory}"
PUBLISH_KEEP="${PUBLISH_KEEP:-3}"

[[ "$PUBLISH_SOURCE" = /* && -d "$PUBLISH_SOURCE" && -f "$PUBLISH_SOURCE/index.html" ]]
[[ "$PUBLISH_IDENTITY" = /* && -f "$PUBLISH_IDENTITY" ]]
[[ "$PUBLISH_HOST" =~ ^[a-zA-Z0-9_.-]+@[a-zA-Z0-9_.-]+$ ]]
[[ "$PUBLISH_ROOT" =~ ^/[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)+$ ]]
[[ "$PUBLISH_KEEP" =~ ^[1-9][0-9]{0,3}$ ]]

ssh_options=(-i "$PUBLISH_IDENTITY" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes)
remote() { ssh "${ssh_options[@]}" "$PUBLISH_HOST" "$@"; }
release=$(remote bash -s -- "$PUBLISH_ROOT" <<'REMOTE'
set -euo pipefail
cd "$1"
mkdir -p releases
exec 9>.static-publish.lock
flock -x 9
last=0
if [[ -f .static-release-counter ]]; then
    read -r last < .static-release-counter
    [[ "$last" =~ ^(0|[1-9][0-9]{0,14})$ ]]
fi
for dir in releases/*; do
    n=${dir##*/}
    [[ "$n" =~ ^[1-9][0-9]{0,14}$ ]] || continue
    if (( n > last )); then last=$n; fi
done
next=$((last+1))
printf '%s\n' "$next" > .static-release-counter.tmp
mv -Tf .static-release-counter.tmp .static-release-counter
mkdir "releases/$next"
mkdir "releases/$next/public"
printf '%s\n' "$next"
REMOTE
)
[[ "$release" =~ ^[1-9][0-9]{0,14}$ ]]
printf -v transport '%q ' ssh "${ssh_options[@]}"
rsync -rt --chmod=D755,F644 -e "$transport" -- "$PUBLISH_SOURCE/" "$PUBLISH_HOST:$PUBLISH_ROOT/releases/$release/public/"
remote bash -s -- "$PUBLISH_ROOT" "$release" "$PUBLISH_KEEP" <<'REMOTE'
set -euo pipefail
root=$1
release=$2
keep=$3
cd "$root"
exec 9>.static-publish.lock
flock -x 9
test -f "releases/$release/public/index.html"
test -L current
active=$(readlink -f current)
if [[ "$active" == "$root/releases/"* ]]; then
    n=${active##*/}
    if [[ "$n" =~ ^[1-9][0-9]{0,14}$ ]] && (( n >= release )); then
        echo "A newer release is already active" >&2
        exit 1
    fi
fi
ln -s "$root/releases/$release" ".current-$release"
mv -Tf ".current-$release" current
touch "releases/$release/.published"
count=1
while IFS= read -r old; do
    [[ "$old" =~ ^[1-9][0-9]{0,14}$ ]] || continue
    [[ "$old" != "$release" && -d "releases/$old" && ! -L "releases/$old" && -f "releases/$old/.published" ]] || continue
    if (( count < keep )); then
        count=$((count+1))
    else
        rm -rf -- "releases/$old"
    fi
done < <(printf '%s\n' releases/* | sed 's|^releases/||' | sort -nr)
REMOTE
