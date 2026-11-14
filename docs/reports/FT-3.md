# FT-3 Back from folder mode to "sync everything" (FR-39 follow-up)

**What changed.** `cloudferry folders disable <pair> [--include-off a,b] [--yes]`, `POST /v1/pairs/{name}/folders/disable`, and "Sync everything again…" in the app's Folders screen. User-started only, under RunIdle (I1). Steps: refuse if a folder is guard-blocked or missing; refuse unless every off/new folder is named in `include_off`; one folder-mode sync through the syncer (must be OK); a whole-pair link preview that may differ only inside the named off folders; apply it (differing files keep both versions, D-030; nothing deleted); only then move the units state aside (`units-old-<ts>`, never deleted). Any failure before the move leaves folder mode exactly as it was.

**Note.** A file deleted locally in a folder while it was off comes back from the cloud on disable (safe direction: nothing is deleted).

**Tests.** 5 new, all real rclone on temp dirs. archtest I1 allow-list: only `DisableFolders` / the `FoldersDisable` handler. Merged cleanly; checks on main run with the next commit.
