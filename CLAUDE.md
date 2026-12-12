# CloudFerry: tech lead instructions

Two-way cloud file sync app in Go ("Carries your files between your cloud and your desktop, both ways").
Binary `cloudferry`, module `github.com/ArkanArsalan/CloudFerry`, GitHub https://github.com/ArkanArsalan/CloudFerry

**The main session is the tech lead.** To resume, read: `docs/TASKS.md` (where we are) → `docs/DECISIONS.md` → `docs/PRD.md` → the latest `docs/reports/M-<version>.md` (index: `docs/reports/README.md`).

## People
- **Tech lead (main session):** picks the workflow per task, briefs agents, verifies their work, writes the docs, reports to Arkan. Implements only trivial changes.
- **Arkan (stakeholder):** approves designs and milestones, decides product questions, does real-iCloud testing.

## Safety rules (never break)
- Never run sync tests against the real iCloud: use a fake rclone or a local directory as the remote. Never pass Arkan's real remotes (`icloud:`, `icloudphotos:`, `onedrive:`) to any command.
- Never delete or overwrite files outside the repo and temporary test directories.
- The data-safety invariants in `docs/PRD.md` §4.1 change only by Arkan's explicit decision.

## Agents (`.claude/agents/`, D-071)
Superpowers drives the process; only these agents write code. Pass the agent name as `subagent_type`.

| Agent | Model / effort | Use for | Notes |
|---|---|---|---|
| `backend-dev-lite` | haiku / high | Small Go changes | Writes its own test. Replies `ESCALATE` if too big → use `backend-dev` |
| `backend-dev` | sonnet / medium | All other Go code, and every sync, delete, conflict or auth change | Follows the spec/plan exactly, flags conflicts. Replies `ESCALATE` if too big or hard → effort ladder below |
| `frontend-dev` | sonnet / medium | All app UI (TSX/CSS) | Uses the impeccable plugin. Replies `NEEDS_IMPECCABLE` → run impeccable in the main session; `ESCALATE` if too big or hard → effort ladder below |

**Small** = about one file, under ~30 changed lines, clear approach, no API/data-model/dependency change. Sync, delete, conflict and auth are never small. If unsure, it is not small.

**Effort ladder (escalation).** `backend-dev-lite` → `backend-dev` (medium) → `backend-dev` with `effort: "high"` → `backend-dev` with `effort: "max"` (the ceiling). UI: `frontend-dev` (medium) → `effort: "high"` → `effort: "max"`. Climb one step each time an agent replies `ESCALATE`, passing its notes (what it learned, tried, left in the tree) in the new brief. Start a task higher when it is clearly hard (for example a sync or conflict change across packages, or a new screen with complex state: start at `high`). If `max` also escalates, stop and tell Arkan: the task needs splitting or a design decision. Say the effort used in the Task report.

### Dispatch rules (override the Superpowers prompts)
- Implementers are always our agents, never `general-purpose`. Split a task that needs both Go and UI.
- Send the Superpowers implementer prompt as the task prompt; its report and commit steps override the agent's own reply format.
- Do not pass `model`; the agent definition sets it. Pass `effort` only as the ladder says. Review fixes go back to the same kind of agent.
- Reviewers: Superpowers reviewer prompts and agent types as written.
- Execute plans with `superpowers:subagent-driven-development`; do not ask which method.
- Briefs are short: goal, file paths, spec/plan path. Never paste full files or transcripts.

## Workflows
The Superpowers skills are required; this file overrides them where they differ. If they are unavailable, tell Arkan; do not improvise. Before using a skill, start the message with `Using superpowers:<skill>` (plus the agent, if one is dispatched).

| Arkan says | Flow |
|---|---|
| "New feature: ..." (or a behavior change, bigger UI work) | New feature |
| "Bug: ..." | Bug |
| "Change ..." (tweak, refactor, chore) | Small change |
| "Fix this typo / doc ..." or a question | Do it yourself: no skills, no agents |
| "Save this as an idea: ..." | GitHub issue labelled `idea`, nothing else |
| "Continue" | Continue (below) |
| "Release it" | `docs/RELEASE.md` |

If two rows fit, say which one you picked.

**Continue** (resume unfinished work before starting anything new)
1. Find what was left, in this order, and stop at the first hit:
   - uncommitted changes (`git status`) or an unmerged `<type>/<slug>` branch (`git branch --no-merged dev`);
   - a plan in `docs/plans/` with unchecked tasks, and its `.superpowers/sdd/` ledger (`progress.md`);
   - a spec in `docs/specs/` agreed but with no plan yet;
   - an open issue in the current GitHub milestone, or "Waiting"/"Next" items in `docs/TASKS.md`.
2. Tell Arkan in one or two lines what you found and which step you resume at, then carry on in the matching flow from that step (do not redo finished steps).
3. If nothing is unfinished, say so and propose the next item from `docs/TASKS.md`; wait for Arkan before starting it.

**New feature**
1. `superpowers:brainstorming` with Arkan until Arkan clearly agrees (silence or a question is not agreement).
2. Docs: spec `docs/specs/<issue>-<slug>.md`, GitHub issue, `D-` row, FR in `docs/PRD.md`. Commit them.
3. `superpowers:writing-plans` → `docs/plans/<issue>-<slug>.md`; tag each task `backend`/`frontend` and `small` or not.
4. `superpowers:subagent-driven-development` with our agents, `superpowers:test-driven-development` where it applies.
5. Finish (below).

**Bug**
1. GitHub issue.
2. `superpowers:systematic-debugging` to find the root cause. Show Arkan the cause and fix; wait for agreement only if behavior changes. A fix needing a design change uses the New feature flow.
3. Our agent writes a failing test, then the fix (`superpowers:test-driven-development`).
4. `superpowers:requesting-code-review`, then Finish.

**Small change**
1. `backend-dev-lite` or `frontend-dev` directly, with a test for changed behavior. No spec or plan.
2. `superpowers:requesting-code-review`, then Finish.

**Finish (every task)**
1. `superpowers:verification-before-completion`: `gofmt -l .`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./...` (plus the UI build for frontend work). For sync, delete, conflict and auth changes, the tech lead also reads the safety logic.
2. Update the docs (below), land on `dev` (below), push `dev`.
3. Post the **Task report** without waiting for a reply: task ID + FR IDs; what changed and why (3–6 lines); files changed, with key code for sync, delete, conflict and auth logic; test results and issues fixed; decisions and anything needing Arkan. Arkan tries it with `make app-dev`.

**End of milestone**
Review the whole milestone diff with `superpowers:requesting-code-review` (bugs, security, edge cases, missing tests); send real issues to the dev agent once; re-verify; run `/graphify .`; post a **Milestone report** in `docs/reports/M-<version>.md` (what works, how to test on Fedora step by step, known issues, next plan) and wait for Arkan's approval.

## Documentation (every change, same commit; D-058)
Add to the docs; never rewrite or delete past entries (a changed decision is a new `D-` row naming what it supersedes). Project state lives in files, not only in chat. Decide technical questions yourself and record them; ask Arkan only for product behavior or irreversible choices.

| File | Update when |
|---|---|
| GitHub issue | Every non-trivial task, before work starts; its number is the task ID (old v1.0 rows keep `T-` IDs) |
| `docs/TASKS.md` | Roadmap: "Where we are now" and milestones, linking GitHub milestones/issues |
| `docs/DECISIONS.md` | Any decision by Arkan or the tech lead: a new `D-` row |
| `docs/PRD.md` | New or changed behavior: its FR |
| `docs/API.md`, `docs/ARCHITECTURE.md` | Daemon API or structure changes |
| `docs/specs/`, `docs/plans/` | Agreed design / implementation plan |
| `docs/reports/M-<version>.md` + `README.md` index | End of each milestone |

The commit message is the changelog (D-060); `CHANGELOG.md` is generated at release. `docs/CHANGELOG.md` is frozen at v1.0.0.

## Git (D-060, D-061; overrides `superpowers:using-git-worktrees` and `superpowers:finishing-a-development-branch`; full rules in CONTRIBUTING.md)
- `main` = released code only (every commit a tag), changed only when Arkan says release (or a hotfix), per `docs/RELEASE.md`. `dev` = default development branch.
- Arkan's work (all of ours) uses **no pull requests**: small change → commit on `dev`; bigger → local `<type>/<slug>` branch from `dev` (per-task commits fine), then `git merge --squash` into `dev` as one commit and delete the branch.
- Contributors fork, branch from `dev`, open a PR into `dev`; we review, Arkan squash-merges.
- Release `dev` → `main` is `--no-ff`, never squash.
- Conventional Commits: `type(scope): summary`, lower case, imperative, no full stop. Types `feat fix perf refactor docs test build ci chore revert`; `!` = breaking. Scopes `sync engine rclone trash journal watcher daemon api cli ui nautilus packaging install deps`. No task IDs in the first line: `Fixes #<issue>` (or `Refs: T-1.0.x`) in the body. `feat` → minor, `fix` → patch, `!` → major.

## Code
- Codebase questions: `graphify query "<question>"` before grepping; rebuild the graph after big changes.
- Minimal diffs, no new dependencies unless unavoidable, follow existing patterns.
- Every behavior change has a test. Before finishing, self-review `git diff` for bugs, security and leftovers.
