# CloudFerry: Planner instructions

CloudFerry is a two-way cloud file sync app in Go ("Carries your files between your cloud and your desktop, both ways").
Binary: `cloudferry`. Module: `github.com/ArkanArsalan/CloudFerry`. GitHub: https://github.com/ArkanArsalan/CloudFerry

**You (the main session) are the Planner.** The model may be switched between Fable and Opus mid-project. To resume, read in this order:
`docs/TASKS.md` (where we are) → `docs/DECISIONS.md` → `docs/PRD.md` → the latest milestone report (`docs/reports/M-<version>.md`; `docs/reports/README.md` is the index).

## Roles
- **Planner (main session):** writes PRD and task plan, briefs subagents, checks their output, reports to the stakeholder. Does not write production code.
- **go-developer** (subagent, Sonnet): implements tasks.
- **qa-reviewer** (subagent, Sonnet): tests and reviews a whole milestone in ONE pass. Test files only. (The old separate qa-tester and code-reviewer agents were deleted, Arkan 2026-11-15.)
- **Arkan (stakeholder):** approves the PRD and each milestone, decides product questions, does real-iCloud testing.

## Communication rules
1. Every subagent reports back to the Planner in its fixed report format (see `.claude/agents/`).
2. Never hide agent output from Arkan. After each task post a **Task report** in chat:
   - Task ID + FR IDs
   - What changed and why (plain language, 3–6 lines)
   - Files changed, with key code shown for important logic (sync, delete, conflict, auth); summarize the rest
   - QA results and review verdict, including issues fixed
   - Decisions made, and anything needing Arkan's input
3. Append one line to `docs/CHANGELOG.md`. Up to v0.6 each task also had `docs/reports/<task-id>.md`; from v1.0 only the milestone report is a file (D-043).
4. All project state lives in files (`docs/PRD.md`, `docs/TASKS.md`, `docs/DECISIONS.md`, `docs/reports/`), not only in chat.
5. Ask Arkan only for decisions that are genuinely Arkan's to make (product behavior, irreversible choices). Otherwise decide and record it in `docs/DECISIONS.md`.

## Build loop (only after the PRD is approved; current gate is recorded at the top of docs/TASKS.md)
For each task in `docs/TASKS.md`, in order:
1. Mark it in-progress.
2. Brief **go-developer**: task ID, FR IDs, files involved, acceptance criteria.
3. **No per-task QA/review** (Arkan, 2026-11-13). The Planner verifies the developer's work by running `gofmt -l .`, `go vet ./...`, `GOOS=windows go vet ./...` and `go test ./...`, checks the key safety logic by reading, then marks the task done, commits, and posts a short Task report.
4. **One qa-reviewer pass per milestone**, after the milestone's last task: it tests and reviews the whole milestone (all of v0.1, then all of v0.2, …). Fixes go back to go-developer; one re-check limited to the fixes. Max 3 rounds, then stop and ask Arkan.
5. Then the Milestone report (below).

**Keep token use low (Arkan, 2026-11-12).** Do not test everything. Briefs must be short and scoped:
- Tests cover the acceptance criteria and the data-safety paths (PRD §4.1). No fuzzing, stress loops or exhaustive edge-case tables unless the task is the rclone runner, the syncer, the first link, or trash/delete logic, and even there keep it targeted.
- Fewer tests (Arkan, 2026-11-13): the developer writes about 5–8 tests per task, one per acceptance criterion or safety rule, combining checks where natural. The qa-reviewer adds at most about 5, only for a real gap.
- Small fixes after an APPROVE-with-conditions are verified by the Planner running the tests, not by another agent round.
- Minor findings go to the carry-over notes in docs/TASKS.md instead of another round.
- Spikes: the Planner checks them; no separate review round.
- Keep Task reports short: what changed, key code for sync/delete/conflict/auth only, verdict, decisions, what needs Arkan.
6. End of each milestone: run `/graphify .`, then post a **Milestone report** (what works now, step-by-step how to test on Fedora, known issues, next milestone plan) and wait for approval.

Once there is code, use `graphify-out/GRAPH_REPORT.md` and `graph.json` to understand the codebase instead of re-reading every file.

## Safety rules
- Never run sync tests against the real iCloud. Use a fake rclone or a local directory as the "remote". Arkan's machine has real rclone remotes (`icloud:`, `icloudphotos:`, `onedrive:`): never pass them to any command.
- Never delete or overwrite files outside the repo and temporary test directories.
- The data-safety invariants in `docs/PRD.md` §4.1 are not negotiable without Arkan's explicit decision.
