# CO-1 Carry-over fixes

- Nautilus extension: status cache capped at 50 000 entries; every Nautilus entry point catches all errors (1 test).
- `folders enable`: its first whole-pair sync now runs through the syncer (`Syncer.SyncHeld`, only inside RunIdle, never forced; journal ack, history, status and file status updated like a normal sync). 1 test.
- `cloudferry folders enable` asks y/N (no way back yet) unless `--yes`.
- App: switching a folder off with "Remove from this computer" warns that unsynced local changes go to the trash, not to iCloud.
- Not changed: seeding the file-status tracker's ack mark from the journal snapshot would drop pending entries; the current code is right.
- App bindings regenerated for the T-0.3.10 `rclone_config_encrypted` field.

Checks (Planner run): gofmt, vet (linux + windows), `go test ./...`, `make nautilus-test` (9), `make app`: clean.
