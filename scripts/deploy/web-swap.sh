# The hub's web client swapped in from a tar stream on stdin. scripts/deploy/deploy.sh (upload_web) sends this over ssh
# after the state root's prefix, which sets PERSONA_HOME. The new build goes to web.new, then takes web's place by
# renames.
#
# The previous build's own hashed assets go along into the new one, never over a file of the new build: a page still
# open from before loads its lazy chunks (dialogs, panes, pages) instead of a 404, which the hub answers for a missing
# assets/ file (#20716). Each build records its own list in .assets-own (a hidden file, which the hub does not serve),
# so the directory holds the current and the previous build, not every build ever.
set -e
root=$PERSONA_HOME
rm -rf "$root/web.new"
mkdir -p "$root/web.new"
tar -xzf - -C "$root/web.new"
(cd "$root/web.new" && if [ -d assets ]; then find assets -type f > .assets-own; else : > .assets-own; fi)
if [ -d "$root/web/assets" ]; then
  # a build deployed before the lists existed: all of its assets, once
  own="$root/web/.assets-own"
  if [ ! -f "$own" ]; then
    own="$root/web.new/.assets-previous"
    (cd "$root/web" && find assets -type f > "$own")
  fi
  (cd "$root/web" && while IFS= read -r f; do
    [ -f "$f" ] && [ ! -e "$root/web.new/$f" ] || continue
    mkdir -p "$root/web.new/$(dirname "$f")"
    cp -p "$f" "$root/web.new/$f"
  done < "$own")
  rm -f "$root/web.new/.assets-previous"
fi
rm -rf "$root/web.old"
[ ! -d "$root/web" ] || mv "$root/web" "$root/web.old"
mv "$root/web.new" "$root/web"
rm -rf "$root/web.old"
