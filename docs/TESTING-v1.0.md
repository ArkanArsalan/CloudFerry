# Testing CloudFerry v1.0 on Fedora

Two parts: A runs by itself in a sandbox and is safe to run any time; B is the manual checklist against your real iCloud.

## Part A: sandbox self-test

```bash
cd ~/Projects/CloudFerry
make build                         # the script builds bin/cloudferry itself if it is missing
scripts/selftest.sh                # about 2 minutes; or: make selftest
scripts/selftest.sh --verbose      # show every cloudferry command
scripts/selftest.sh --keep /tmp/cf-sandbox   # keep the sandbox (must be empty or new) to look inside
scripts/selftest.sh --app          # also start app/build/bin/cloudferry-app in the sandbox; press Enter to go on
```

Needs `rclone` (the script refuses to run without it). The script creates a throw-away directory with a fake `HOME`, its own `XDG_*` directories and an rclone config whose only remote is `cfsandbox:`, an `alias` to a local folder that plays the cloud. It refuses to run unless `HOME` is the sandbox, never reads your real `~/.config/cloudferry`, state or rclone config, and never mentions icloud. It stops its daemon and deletes the sandbox on exit (unless `--keep`).

Each step prints `PASS`, `FAIL` or `SKIP` with a reason; the exit code is non-zero if anything failed. It checks: daemon starts without a config; home-mode pair; `folders home` list without hidden entries; switch-on of `Documents` moves only that folder; `folders home files on` moves only visible top-level files; edits both ways; conflict keeps both versions; deletes, trash list and restore; the delete guard and `sync --confirm-deletes` (both directions); new folders on either side; switch-off keeps both copies and the folder does not come back; `link` refused on a home-mode pair; history, config and state not readable by group/others.

Note on deletes: CloudFerry's trash holds what a *sync* removes or overwrites on this computer (PRD FR-9). A file you delete yourself is deleted in the cloud copy (iCloud keeps it in Recently Deleted) and does not go to CloudFerry's trash; a file deleted in the cloud goes to the local trash. The script tests exactly that.

What it cannot prove: real iCloud behaviour (sign-in, 2FA, Apple's rate limits and quirks, names iCloud rejects, the iPhone), the systemd service, Nautilus, the keyring, the look and feel of the app, big folders and slow networks. That is part B.

Known gap: `cloudferry folders home` does not print folder sizes (the API has them, the app shows them), so that check is a SKIP.

## Part B: real iCloud checklist

Run every command from `~/Projects/CloudFerry`; where a step says `cloudferry …`, type `./bin/cloudferry …` (until the package is installed). Use a test folder name and test files only. Do not switch on your real Documents until step 12 is happy.

1. Reset to a new user (moves your current setup aside, nothing is deleted):
   ```bash
   cd ~/Projects/CloudFerry
   ./bin/cloudferry service uninstall 2>/dev/null
   B=bak-$(date +%Y%m%d-%H%M%S); echo "backup suffix: $B"
   for d in ~/.config/cloudferry ~/.local/state/cloudferry ~/.local/share/cloudferry ~/.local/share/cloudferry-app; do
     [ -e "$d" ] && mv "$d" "$d.$B"
   done
   ```
   Write down the backup suffix it prints: you need it to undo (last step).
   Expect: `cloudferry status` says there is no config file.
2. Start the service: `cloudferry service install` then `cloudferry service status`. Expect: running.
3. Open the CloudFerry app. Onboarding: sign in to iCloud (2FA), enter the folder name `CF Test` (not `Fedora Link`), continue. Expect: nothing is uploaded yet; folder list shows your home folders, all off.
4. Make a test folder and switch only it on:
   ```bash
   mkdir -p ~/CFTest/sub && echo hello > ~/CFTest/a.txt && echo deep > ~/CFTest/sub/b.txt
   ```
   In onboarding, choose only `CFTest` and press **Start** (or later: switch it on in the Status tab). Expect: the main page opens at once; the row shows "Checking… N of M files", then **Checked: 2 to upload** with Review / Start / Cancel, and a desktop pop-up "CFTest checked: review and press Start". Press **Start**: progress, then **Synced** and a pop-up "CFTest is synced". (CLI alternative: `cloudferry folders home on <pair> CFTest`.) `cloudferry folders home <pair>` shows every other folder `off`.
5. iPhone: Files app > iCloud Drive > `CF Test` > `CFTest`. Expect: `a.txt` and `sub/b.txt` there.
6. Fedora to iPhone: `echo more >> ~/CFTest/a.txt`. Expect: within about a minute the iPhone shows the change.
7. iPhone to Fedora: edit `b.txt` or add `c.txt` on the iPhone. Expect: it arrives in `~/CFTest` within the poll interval (or run `cloudferry sync`).
8. New folder from iPhone: create `FromPhone` with a file inside `CF Test`. Expect: after a sync it appears as `~/FromPhone` and shows `on`. A folder made in `~` (e.g. `~/NewLocal`) shows `off` and is not uploaded.
9. Switch off: switch `CFTest` off in the app. Expect: files stay on both sides; edits are no longer synced; deleting `~/CFTest` locally and syncing does not bring it back.
10. Progress and Cancel: make a big test folder (`mkdir ~/CFBig && for i in $(seq 1 5); do head -c 100M /dev/urandom > ~/CFBig/f$i.bin; done`), switch it on, watch the progress bar, press Cancel part-way. Expect: it stops, the folder is `off`, nothing is deleted anywhere. Switch on again to finish, then remove the test data in `~/CFBig` and the cloud.
11. Nautilus: `cloudferry integration install`, `nautilus -q`, open `~/CFTest` (switch it on again). Expect: emblems and the Sync status column; right-click actions work.
12. Keyring: `cloudferry keyring status`. Expect: encrypted, key readable. Log out and in again, `cloudferry status`. Expect: still signed in, no password prompt for CloudFerry.
13. Delete guard (real): in `~/CFTest` create 15 files, let them sync, delete 13 locally. Expect: sync stops with "too many deletes"; `cloudferry sync --confirm-deletes <pair>` applies it.
14. Private files: `stat -c '%a %n' ~/.local/state/cloudferry/history.db ~/.config/cloudferry/config.toml`. Expect: no group/other bits.
15. Undo (optional, to go back to the setup you had before step 1; `<suffix>` is what step 1 printed):
   ```bash
   cd ~/Projects/CloudFerry && ./bin/cloudferry service uninstall
   for d in ~/.config/cloudferry ~/.local/state/cloudferry ~/.local/share/cloudferry ~/.local/share/cloudferry-app; do
     [ -e "$d.<suffix>" ] && { mv "$d" "$d.test-run" 2>/dev/null; mv "$d.<suffix>" "$d"; }
   done
   ./bin/cloudferry service install
   ```
   Nothing is deleted: the test run's own settings are kept as `*.test-run`. Remove the test folders in `~` and in iCloud by hand.
