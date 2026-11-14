# FT-2 One blocked folder no longer blocks the pair (FR-39 follow-up)

**What changed.** In folder mode, a folder stopped by the delete guard or a missing folder makes the pair `attention` ("folder X needs you: …"), not `blocked`; the other folders keep syncing on changes and on the poll. New engine outcome `PartlyBlocked` with `Result.Blocked`. Automatic runs skip the blocked folder (no re-trip); a user Sync now retries it (guarded, not forced); Confirm deletes forces only guard-blocked folders in one user-started run (I4). Whole mode and a pair where no folder ran OK keep the old `blocked`. Notification once on entering the state. Merged with T-0.2.7: a targeted run never blocks the pair and still reports blocked folders outside its targets.

**Ack (I6).**
```go
case engine.PartlyBlocked:
	// NOTHING is acknowledged: the journal cannot say which entries belong to the
	// skipped folders. Entries stay pending until a run that ends OK acks its mark.
	s.succeeded(r, false)
```

**Tests.** 8 new (engine, syncer, Only + blocked). gofmt, vet (linux + windows), `go test ./...`: clean on main after merge (Planner run). Conflicts with T-0.2.7 resolved by the developer in its branch.

**Carry-over.** While a folder is blocked, the pending count stays up for all folders until the next fully OK run. One confirm covers all guard-blocked folders. The app has no Confirm deletes button at all (new task APP-1).
