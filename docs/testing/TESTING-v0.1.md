# Testing CloudFerry v0.1 on your Fedora machine

This is a test with a **throwaway** folder. Use files you can lose. Do not point CloudFerry at real documents yet.

If you already cloned `~/CloudFerry-build` earlier, update it first: `cd ~/CloudFerry-build && git pull && make build`.

## 1. Build

Build from a clean copy of the GitHub version, so you never test code that is still being worked on in `~/Projects/CloudFerry`:

```bash
git clone https://github.com/ArkanArsalan/CloudFerry ~/CloudFerry-build
cd ~/CloudFerry-build
make build
./bin/cloudferry version
```

All commands below are run from `~/CloudFerry-build`. To get a newer version later: `cd ~/CloudFerry-build && git pull && make build`.

## 2. Make a test folder with a few files

Do **not** use `~/iCloud` (that is your live rclone mount; CloudFerry refuses it anyway).

```bash
mkdir -p ~/CloudFerryTest
echo "hello from fedora" > ~/CloudFerryTest/fedora.txt
echo "second file"       > ~/CloudFerryTest/notes.txt
mkdir -p ~/CloudFerryTest/sub && echo "nested" > ~/CloudFerryTest/sub/deep.txt
```

## 3. Write the config

```bash
mkdir -p ~/.config/cloudferry
cat > ~/.config/cloudferry/config.toml <<'EOF'
[[pair]]
name        = "test"
local       = "~/CloudFerryTest"
provider    = "icloud"
remote      = "icloud"            # your existing rclone remote
remote_path = "CloudFerry-Test"   # a NEW folder in iCloud Drive, created by link
EOF
```

CloudFerry only ever touches `iCloud Drive/CloudFerry-Test`. Nothing else in your iCloud Drive.

## 4. First link

```bash
./bin/cloudferry link test
```

Read the preview. It should say the cloud folder did not exist and was created, and list your 3 files to upload. Answer `y`.

Check on the iPhone: Files app → iCloud Drive → `CloudFerry-Test`. The files should be there (iCloud can take a minute to show them). You will also see `.cloudferry-marker` locally (hidden file); leave it alone, it is how CloudFerry notices a missing folder.

If the link fails with a message about login, session or authentication, your iCloud session has expired: refresh it with `rclone config reconnect icloud:` (your usual workaround), then run `link` again. Running it again is safe.

## 5. Run and try both directions

Terminal 1:
```bash
./bin/cloudferry run
```

Terminal 2:
```bash
cd ~/CloudFerry-build
echo "edited on fedora $(date)" >> ~/CloudFerryTest/notes.txt
./bin/cloudferry status
```

- **Laptop → iPhone:** within about 10 s terminal 1 logs a sync; the edit shows on the iPhone.
- **iPhone → laptop:** on the iPhone, add a file or edit one in `CloudFerry-Test`. Within about 2–3 minutes it appears in `~/CloudFerryTest` (CloudFerry polls iCloud every 2 minutes). `./bin/cloudferry sync` makes it check right away.
- **Delete:** delete one file locally; it disappears on the iPhone. With only 4 files, deleting 2 or more at once trips the delete guard (more than 25 %): `status` then shows the pair blocked, and nothing is deleted until you run `./bin/cloudferry sync --confirm-deletes test` (stop `run` first).
- **Conflict (optional):** edit the same file on both sides between syncs (stop `run`, edit on both, start `run`). The newer edit keeps the name; the other becomes `name.conflict1.ext` on both sides.

- **Offline:** with `run` active, turn Wi-Fi off, edit a file, wait a minute: `status` should say `offline` (not `blocked`). Turn Wi-Fi on: the edit goes up by itself.
- **Trash:** a file that a sync removes or overwrites on the laptop is kept in `~/.local/share/cloudferry/trash/test/<run>/`.

Stop with Ctrl+C in terminal 1.

## 6. Background service (optional, after step 5 works)

```bash
./bin/cloudferry service install      # starts now and at every login
./bin/cloudferry service status
journalctl --user -u cloudferry -f    # its log
```

Before `sync --confirm-deletes`, stop it with `systemctl --user stop cloudferry`. Remove it with `./bin/cloudferry service uninstall`.

## 7. What to send me

- The link preview text (step 4), especially whether it shows a "compared by size only" warning.
- The output of `./bin/cloudferry status` after step 5.
- Anything in terminal 1 (or the journal) marked `ERROR` or `WARN`.
- If `status` ever shows `blocked` or `backoff` with an rclone message, copy that message: it tells me how iCloud reports expired logins and network errors, which could not be tested here.
- Anything that surprised you.

## Undo everything

```bash
./bin/cloudferry service uninstall   # if you installed it
rm -rf ~/CloudFerryTest ~/.config/cloudferry ~/.local/state/cloudferry ~/.local/share/cloudferry
```
and delete the `CloudFerry-Test` folder in iCloud Drive from the iPhone.
