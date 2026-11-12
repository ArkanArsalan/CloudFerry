#!/bin/bash
# Scenario C: normal sync operations after link
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-230; }
step() { echo; echo "######## C: $1"; }
SYNC() { bs --max-delete 80 | short | grep -vE "checking for diffs|changes:|Modified|Applying|File changed|File is new|File was deleted" | sh; }
linked 16; P="$SPIKE/s16"
mkdir "$P/local/olddir"; echo "in olddir" > "$P/local/olddir/f.txt"; echo "to rename" > "$P/local/old-name.txt"; echo "to edit" > "$P/local/edit-me.txt"; echo "to delete" > "$P/local/delete-me.txt"
echo "rem edit" > "$P/local/redit.txt"; echo "rem del" > "$P/local/rdel.txt"; mkdir "$P/local/emptydel"; mkdir "$P/local/dirwithfile"; echo x > "$P/local/dirwithfile/x.txt"
bs --max-delete 80 >/dev/null; echo "(setup synced)"
step "new local file, new remote file, new local nested dir with file, empty local dir"
echo "new local" > "$P/local/newlocal.txt"; echo "new remote" > "$P/remote/newremote.txt"; mkdir "$P/local/a1" "$P/local/a1/a2"; echo deep > "$P/local/a1/a2/deep.txt"; mkdir "$P/local/emptynew"
SYNC; tree "$L" | sh; tree "$R" | sh
step "edit local, edit remote, delete local, delete remote"
echo "edited local" > "$L/edit-me.txt"; echo "edited remote" > "$R/redit.txt"; rm "$L/delete-me.txt"; rm "$R/rdel.txt"
SYNC; tree "$L" | sh; echo "trash:"; tree "$T" | sh
step "rename local file, rename directory (local), delete empty dir (local), remove empty dir remote"
mv "$L/old-name.txt" "$L/new-name.txt"; mv "$L/olddir" "$L/renameddir"; rmdir "$L/emptydel"; rmdir "$R/emptynew"
SYNC; tree "$L" | sh; tree "$R" | sh
step "rename remote file + dir remote"
mv "$R/newremote.txt" "$R/renamed-remote.txt"; mv "$R/dirwithfile" "$R/dirwithfile2"
SYNC; tree "$L" | sh
step "odd names: spaces, unicode, leading dot, NFD unicode, colon, trailing space, very long name"
echo a > "$L/with space.txt"; echo b > "$L/résumé – 日本語.txt"; echo c > "$L/.dotfile"; echo d > "$L/.config.d.txt"
echo e > "$L/$(printf 'cafe\xcc\x81-nfd.txt')"; echo f > "$L/colon:name.txt"; echo g > "$L/$(printf 'x%.0s' $(seq 1 200)).txt"; echo h > "$L/emoji-😀.txt"; echo i > "$L/trailing-space.txt "; mkdir "$L/dir with space"; echo j > "$L/dir with space/in.txt"
SYNC; tree "$R" | sh | cut -c1-120
echo "--- bytes of NFD name preserved on remote?"; ls "$R" | grep -a 'cafe' | od -c | head -3
step "no-change run (timing + log)"
time (bs >/dev/null)
bs | short | sh
step "symlink on local side"
ln -s edit-me.txt "$L/link-to-edit"; SYNC; tree "$R" | sh | grep -i link
step "file with same name as existing dir? skip. File modified while sync is not tested here."
