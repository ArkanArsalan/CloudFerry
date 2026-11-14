# M-R1 Milestone QA: everything since M-0.4

Covers T-0.3.10 (keyring), CO-1, T-0.6.1/T-0.6.4 (packaging), T-0.2.6/T-0.2.7 (changed-paths, D-041), T-0.2.8 (fault tests), FT-2 (per-folder blocking), FX-1 (Pdeathsig, NFC/NFD), APP-1 (confirm deletes in the app). FT-3 and T-0.6.3 were merged after the review.

**Verdict: APPROVE with conditions → condition fixed.** No data-loss path found. I6 (ack), I4 (force), I1 (no new resync path), keyring key order, Pdeathsig, the NFC detector and packaging "not needed" paths all PASS.

**Fixed (major, not data loss).** rclone output mentioning a file name like `unable to decrypt configuration.txt` could classify a failed run as KeyUnavailable, hiding a delete-guard stop. The key signal now counts only on rclone's own config-load failure lines, at error level, with object names stripped, before any work was done. QA test un-skipped and passing; real encrypted round trip still passes. `go mod tidy`: golang.org/x/text is now a direct requirement.

**Minor (by design).** Changes in a folder that is switched off are acknowledged without syncing; FT-3 (back to whole mode) does a full comparison and does not rely on that.

Checks (Planner run): gofmt, vet (linux + windows), `go test ./...` incl. e2e.
