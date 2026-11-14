# APP-1 Confirm deletes in the desktop app (FR-9, I4)

**What changed.** When the delete guard stops a pair (`blocked` + DeleteGuard) or a folder (`attention` with files that would be deleted), the pair card shows a panel: how many files would be deleted and in which folder, the first 20 names ("…and N more"), "Nothing has been deleted", where deleted files go (CloudFerry's trash locally, iCloud's Recently Deleted in the cloud). Buttons: "Review in folder" and "Allow these deletes…" → a confirm dialog naming the count → `ConfirmDeletes` (one sync, force only for the blocked folders). Never automatic, no "don't ask again". A 409 from the daemon is shown as is.

**Files.** `app/internal/bridge/bridge.go` (+ test), `app/frontend/src/{App.tsx,model.ts,style.css}`, regenerated bindings.

**Checks.** `make app`, app gofmt / `go vet -tags purego` / bridge tests, root vet and tests: clean (Planner run). Not seen on screen yet.

**Known limits.** The daemon caps the list at 50, so a long list reads "50 or more files".
