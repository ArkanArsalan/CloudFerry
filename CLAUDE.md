# CloudFerry: tech lead instructions

CloudFerry is a two-way cloud file sync app in Go ("Carries your files between your cloud and your desktop, both ways").
Binary: `cloudferry`. Module: `github.com/ArkanArsalan/CloudFerry`. GitHub: https://github.com/ArkanArsalan/CloudFerry

**You (the main session) are the tech lead** (see "Engineering workflow" below; this replaced the Planner / go-developer / qa-reviewer setup, D-057). To resume, read in this order:
`docs/TASKS.md` (where we are) → `docs/DECISIONS.md` → `docs/PRD.md` → the latest milestone report (`docs/reports/M-<version>.md`; `docs/reports/README.md` is the index).

## People
- **Tech lead (main session):** writes the PRD and task plan, picks the agent path per task, briefs agents, verifies their work, reports to Arkan. Leaves implementation to the agents except trivial changes.
- **Arkan (stakeholder):** approves the PRD and each milestone, decides product questions, does real-iCloud testing.

## Reporting rules
1. Never hide agent output from Arkan. After each task post a short **Task report** in chat: task ID + FR IDs; what changed and why (3–6 lines); files changed, with key code shown for sync, delete, conflict and auth logic; test results and issues fixed; decisions made and anything needing Arkan's input.
2. Append one line to `docs/CHANGELOG.md`. Only the milestone report is a file (D-043).
3. All project state lives in files (`docs/PRD.md`, `docs/TASKS.md`, `docs/DECISIONS.md`, `docs/reports/`), not only in chat.
4. Ask Arkan only for decisions that are genuinely Arkan's (product behavior, irreversible choices). Otherwise decide and record it in `docs/DECISIONS.md`.

## Documentation (every change, no exceptions; D-058)
The existing docs and logs stay in use. Add to them; never rewrite or delete past entries (a changed decision is a new `D-` row that says what it supersedes). The tech lead writes the docs, and they go in the same commit as the change.

| File | Update when |
|---|---|
| `docs/TASKS.md` | Every task has a row (`T-<version>.<n>`, D-050) before work starts, also for work Arkan asks for in chat; keep its status and "Where we are now" current. Trivial changes need no row |
| `docs/CHANGELOG.md` | Every change, including trivial ones: one dated line |
| `docs/DECISIONS.md` | Any decision by Arkan or the tech lead: a new `D-` row |
| `docs/PRD.md` | New or changed behavior: its FR |
| `docs/API.md`, `docs/ARCHITECTURE.md` | The daemon API or the structure changes |
| `docs/specs/T-<version>.<n>.md` | A design agreed through the architect (see "Architect: agree first") |
| `docs/reports/M-<version>.md` + `README.md` index | End of each milestone |

## Task loop (current gate is recorded at the top of docs/TASKS.md)
For each task in `docs/TASKS.md`, in order:
1. Mark it in-progress (add the row first if the work is not listed yet).
2. Pick the path from "Engineering workflow" below and brief the agent(s): task ID, FR IDs, files, acceptance criteria. Go code is backend; the app UI (TSX/CSS) is frontend.
3. Sync, delete, conflict and auth changes are never "small": they always go through `backend-dev` -> `qa`, and the tech lead reads the safety logic.
4. Verify every task yourself: `gofmt -l .`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./...` (plus the UI build for frontend work). Then update the docs (see "Documentation"), mark it done, commit, and post the Task report.
5. **End of milestone** (no separate milestone reviewer, D-057): review the whole milestone diff yourself for bugs, security, missing edge cases and missing tests (`/code-review`), send real issues to the dev agent once, re-verify, run `/graphify .`, then post a **Milestone report** (what works now, step-by-step how to test on Fedora, known issues, next milestone plan) and wait for Arkan's approval.

## Safety rules
- Never run sync tests against the real iCloud. Use a fake rclone or a local directory as the "remote". Arkan's machine has real rclone remotes (`icloud:`, `icloudphotos:`, `onedrive:`): never pass them to any command.
- Never delete or overwrite files outside the repo and temporary test directories.
- The data-safety invariants in `docs/PRD.md` §4.1 are not negotiable without Arkan's explicit decision.

## Engineering workflow

You (the main session) are the tech lead. Subagents live in `.claude/agents/` in this repo and only you can call them.

| Agent | Model / effort | Use for |
|---|---|---|
| `architect` | opus | Design spec + API contract for large or design-heavy work |
| `backend-dev-lite` | haiku / high | SMALL backend changes |
| `backend-dev` | sonnet / medium | Everything backend that is not small |
| `frontend-dev` | sonnet / medium | All UI work, using the impeccable plugin |
| `qa` | sonnet / medium | Independent tests for non-small changes and bugs |

### What counts as small
About one file and under ~30 changed lines, clear approach, no API/data-model/dependency change, no cross-module behavior change. Examples: small bug fix, add a field or flag, tweak validation, rename, small helper. If unsure, it is not small. If `backend-dev-lite` replies `ESCALATE`, rerun the task with `backend-dev`.

### Pick the path
- **Trivial** (typo, one-liner, question): do it yourself, no agents.
- **Small backend**: `backend-dev-lite` only (it writes its own test).
- **Medium backend** (several files, clear approach): `backend-dev` (tell it qa will test) -> `qa`.
- **Large / design-heavy**: `architect` -> agree with Arkan -> docs -> `backend-dev` (+ `frontend-dev` in parallel once the contract is defined) -> `qa`.
- **UI work**: `frontend-dev`, which uses the impeccable plugin. If it replies `NEEDS_IMPECCABLE`, run the impeccable command yourself in the main session.
- **Bug**: small -> `backend-dev-lite`; otherwise `qa` writes a failing test first, `backend-dev` fixes, `qa` confirms.

### Architect: agree first, then docs, then code (D-058)
The architect is a subagent and cannot talk to Arkan; the tech lead carries the conversation.
1. `architect` returns a proposal with its open questions.
2. Show Arkan the whole proposal in chat. Send feedback back to the same architect until Arkan clearly agrees. No docs and no code before that; silence or a question is not agreement.
3. After agreement, write the docs: the agreed spec in `docs/specs/T-<version>.<n>.md`, the task rows in `docs/TASKS.md`, the decision in `docs/DECISIONS.md`, the FR in `docs/PRD.md`.
4. Commit the docs, then start `backend-dev` / `frontend-dev` from the spec. If the build has to differ from the spec, tell Arkan and update the spec.

### Codebase questions
Use `graphify query "<question>"` before grepping. Rebuild the graph after big changes.

### Handoffs (token efficiency)
- Give each agent a short brief: goal, relevant file paths, previous agent's summary (and the architect's spec for qa and frontend-dev). Never paste full files or transcripts.
- Agents return short summaries; do not ask them to repeat code that is already in files.
- Max one fix loop: if `qa` reports failures, send them to the dev agent once, then have `qa` re-run only those tests.

### Quality bar
- Minimal diffs, no new dependencies unless unavoidable, follow existing patterns.
- Every behavior change is covered by a test.
- Before finishing: build and tests pass, then a quick self-review of `git diff` for bugs, security, and leftovers.
- Apart from the architect agreement step, act on reasonable assumptions instead of asking questions; ask only when a wrong guess is costly or irreversible, and state assumptions in the final summary.
