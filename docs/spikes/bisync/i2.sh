#!/bin/bash
# Scenario I (part 2): after a persistent per-file copy error, can the pair be recovered without --resync?
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-200; }
linked 19; echo secret > "$L/locked.txt"; chmod 000 "$L/locked.txt"; echo ok > "$L/fine.txt"
bs --use-json-log >/dev/null 2>&1; echo "workdir after hard failure:"; ls "$W" | sed 's/proc_self_cwd_s19_local..proc_self_cwd_s19_remote//' | tr '\n' ' '; echo
echo "--- exit code of the failing run:"; rc bisync "$L" "$R" $(BASEFLAGS) >/dev/null 2>&1; echo "(second failing run exit $?)"
echo "--- fix perms; plain re-run (expect: needs resync)"; chmod 644 "$L/locked.txt"; bs | grep -E "^(error|notice)|exit" | sh | head -4
echo "--- restore listings: mv *.lst-err -> *.lst, delete *.lst-new; re-run"
for x in "$W/"*.lst-err; do mv "$x" "${x%-err}"; done; rm -f "$W/"*.lst-new
bs | grep -E "^(error|notice)|Copied|STATS|exit" | sh; tree "$R" | sh | grep -E "fine|locked"
echo "--- next run after that"; bs | grep -E "^(error|notice)|STATS|exit" | sh
echo "################ I10: same failure but with the unreadable file left unreadable and the pair 'restored' each time: does the pair stay usable for OTHER files?"
linked 19; echo secret > "$L/locked.txt"; chmod 000 "$L/locked.txt"
bs >/dev/null 2>&1; for x in "$W/"*.lst-err; do mv "$x" "${x%-err}"; done; rm -f "$W/"*.lst-new
echo new > "$L/other.txt"; bs | grep -E "^(error|notice)|Copied|STATS|exit" | sh | tail -6; tree "$R" | sh | grep -E "other|locked"
chmod 644 "$L/locked.txt"
echo "################ I11: partially failed run: what did it do to files that DID succeed in that run? (listings updated?)"
linked 19; echo secret > "$L/locked.txt"; chmod 000 "$L/locked.txt"; echo ok > "$L/fine.txt"; echo ok2 > "$L/fine2.txt"; echo remote > "$R/fromremote.txt"
bs >/dev/null 2>&1; tree "$R" | sh | grep -E "fine|locked|fromremote"; tree "$L" | sh | grep -E "fromremote"; ls "$W" | sed 's/proc_self_cwd_s19_local..proc_self_cwd_s19_remote//' | tr '\n' ' '; chmod 644 "$L/locked.txt"
