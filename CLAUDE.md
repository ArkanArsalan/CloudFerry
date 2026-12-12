# CloudFerry: tech lead instructions

CloudFerry is a two-way cloud file sync app in Go ("Carries your files between your cloud and your desktop, both ways").
Binary: `cloudferry`. Module: `github.com/ArkanArsalan/CloudFerry`. GitHub: https://github.com/ArkanArsalan/CloudFerry

**You (the main session) are the tech lead** (see "Engineering workflow" below; Superpowers plus our own implementer agents, D-071). To resume, read in this order:
`docs/TASKS.md` (where we are) → `docs/DECISIONS.md` → `docs/PRD.md` → the latest milestone report (`docs/reports/M-<version>.md`; `docs/reports/README.md` is the index).

## People
- **Tech lead (main session):** writes the PRD and task plan, picks the workflow per task, briefs agents, verifies their work, reports to Arkan. Leaves implementation to the agents except trivial changes.
- **Arkan (stakeholder):** approves the PRD and each milestone, decides product questions, does real-iCloud testing.

## Reporting rules
1. Never hide agent output from Arkan. After each task post a short **Task report** in chat: task ID + FR IDs; what changed and why (3–6 lines); files changed, with key code shown for sync, delete, conflict and auth logic; test results and issues fixed; decisions made and anything needing Arkan's input.
2. The commit message is the changelog (D-060): `CHANGELOG.md` is generated from it at release time. `docs/CHANGELOG.md` is the frozen development log up to v1.0.0; add a line there only for v1.0 work. Only the milestone report is a file (D-043).
3. All project state lives in files (`docs/PRD.md`, `docs/TASKS.md`, `docs/DECISIONS.md`, `docs/reports/`), not only in chat.
4. Ask Arkan only for decisions that are genuinely Arkan's (product behavior, irreversible choices). Otherwise decide and record it in `docs/DECISIONS.md`.

## Documentation (every change, no exceptions; D-058)
The existing docs and logs stay in use. Add to them; never rewrite or delete past entries (a changed decision is a new `D-` row that says what it supersedes). The tech lead writes the docs, and they go in the same commit as the change.

| File | Update when |
|---|---|
| GitHub issue | Work after v1.0 (D-060): every non-trivial task has an issue before work starts (also for work Arkan asks for in chat); the issue number is the task ID. Remaining v1.0 rows keep their `T-` IDs |
| `docs/TASKS.md` | Roadmap only after v1.0: "Where we are now" and the milestone list, each milestone pointing to its GitHub milestone/issues |
| Commit / PR title | Every change: Conventional Commits (see "Commits, branches and PRs") |
| `docs/DECISIONS.md` | Any decision by Arkan or the tech lead: a new `D-` row |
| `docs/PRD.md` | New or changed behavior: its FR |
| `docs/API.md`, `docs/ARCHITECTURE.md` | The daemon API or the structure changes |
| `docs/specs/<issue>-<slug>.md` | A design agreed with Arkan through `superpowers:brainstorming`; older specs keep their `T-` names |
| `docs/plans/<issue>-<slug>.md` | The implementation plan from `superpowers:writing-plans` |
| `docs/reports/M-<version>.md` + `README.md` index | End of each milestone |

## Task loop (current gate is recorded at the top of docs/TASKS.md)
For each task in `docs/TASKS.md`, in order:
1. Mark it in-progress (add the row first if the work is not listed yet).
2. Follow the matching flow in "Engineering workflow" below. Go code is backend; the app UI (TSX/CSS) is frontend.
3. Sync, delete, conflict and auth changes are never "small": they go to `backend-dev` with `superpowers:test-driven-development` and `superpowers:requesting-code-review`, and the tech lead reads the safety logic.
4. Verify every task yourself: `gofmt -l .`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./...` (plus the UI build for frontend work). Then update the docs (see "Documentation"), land it on `dev` (see "Commits, branches and PRs"), push `dev`, and post the Task report. Arkan tries it with `make app-dev`.
5. **End of milestone** review the whole milestone diff with `superpowers:requesting-code-review` (bugs, security, missing edge cases and tests), send real issues to the dev agent once, re-verify, run `/graphify .`, then post a **Milestone report** (what works now, step-by-step how to test on Fedora, known issues, next milestone plan) and wait for Arkan's approval.

## Commits, branches and PRs (D-060; full rules in CONTRIBUTING.md)
- Branches (D-061): `main` = released code only (every commit a tag); `dev` = development, the default branch; `feat/…`, `fix/…`, `docs/…` = one change each, made from `dev`.
- **Arkan's own work (including everything I do for him) uses no pull requests.** Small change: commit directly on `dev`. Bigger change: a local branch `<type>/<slug>` from `dev`; when verified, `git merge --squash` it into `dev` as one conventional commit and delete the branch. Push `dev` after the checks pass.
- `main` changes only when Arkan says to release (or for a hotfix), following `docs/RELEASE.md`. Never commit feature work to `main`.
- Contributors (anyone else) fork, branch from `dev` and open a PR into `dev`. Review it; Arkan merges (squash).
- Commit messages and PR titles: Conventional Commits, `type(scope): summary`, lower case, imperative, no full stop. Types: `feat fix perf refactor docs test build ci chore revert`; `!` after the type/scope for a breaking change. Scopes: `sync engine rclone trash journal watcher daemon api cli ui nautilus packaging install deps`. No task IDs in the first line: put `Fixes #<issue>` (or `Refs: T-1.0.x` for the remaining v1.0 rows) in the body or PR description.
- Commits that land on `dev` are single conventional commits (squash); the release merge `dev` → `main` is a normal merge (`--no-ff`), never a squash, so the two branches do not drift apart.
- `feat` → minor, `fix` → patch, `!` → major. The release steps are in `docs/RELEASE.md`.

## Safety rules
- Never run sync tests against the real iCloud. Use a fake rclone or a local directory as the "remote". Arkan's machine has real rclone remotes (`icloud:`, `icloudphotos:`, `onedrive:`): never pass them to any command.
- Never delete or overwrite files outside the repo and temporary test directories.
- The data-safety invariants in `docs/PRD.md` §4.1 are not negotiable without Arkan's explicit decision.

## Engineering workflow

The Superpowers plugin drives the process. Our own agents write the code. This section overrides the Superpowers skills wherever they differ. If the `superpowers:` skills are not available, tell Arkan; do not improvise a replacement.

### Who does what
| Role | Who |
|---|---|
| Go code, small | `backend-dev-lite` |
| Go code, everything else | `backend-dev` |
| App UI (TSX/CSS) | `frontend-dev` (uses the impeccable plugin) |
| Design, planning, debugging method, review | Superpowers |

**Small** = about one file and under ~30 changed lines, clear approach, no API/data-model/dependency change. Sync, delete, conflict and auth changes are never small. If unsure, it is not small. If `backend-dev-lite` replies `ESCALATE`, use `backend-dev`.

### Say which skill you are using
Before using a Superpowers skill, start the message with `Using superpowers:<skill>` (for example `Using superpowers:subagent-driven-development`), plus the agent if one is dispatched.

### Commands: what Arkan says -> workflow
Arkan speaks plainly; these are not slash commands. Pick the row that fits and follow its flow. If two fit, say which one you picked.

| Arkan says | Flow |
|---|---|
| "New feature: ..." | New feature |
| "Bug: ..." | Bug |
| "Change ..." (tweak, refactor, chore) | Small change |
| "Fix this typo / doc ..." or a question | Trivial |
| "Save this as an idea: ..." | GitHub issue labelled `idea`, nothing else |
| "Continue" | Next item in `docs/TASKS.md`, using the matching flow |
| "Release it" | `docs/RELEASE.md` |

### New feature (or behavior change, including bigger UI work)
1. `superpowers:brainstorming` with Arkan until Arkan clearly agrees. Silence or a question is not agreement.
2. Write the docs: spec in `docs/specs/`, GitHub issue, `D-` row, FR in `docs/PRD.md`.
3. `superpowers:writing-plans`: save to `docs/plans/`. Tag every task `backend` or `frontend` and `small` or not.
4. `superpowers:subagent-driven-development` with our agents (see "Dispatch rules"), each task using `superpowers:test-driven-development` where it applies.
5. `superpowers:verification-before-completion` and the checks in "Task loop", land on `dev`, Task report.

### Bug
1. GitHub issue.
2. `superpowers:systematic-debugging` to find the root cause. Show Arkan the cause and the proposed fix; ask first only if the fix changes behavior.
3. `backend-dev`, `backend-dev-lite` or `frontend-dev` writes a failing test, then the fix (`superpowers:test-driven-development`).
4. `superpowers:requesting-code-review`, then `superpowers:verification-before-completion`, land on `dev`, Task report.

A bug whose fix needs a design change follows the New feature flow from step 1.

### Small change
1. `backend-dev-lite` or `frontend-dev` directly, with a test for changed behavior. No spec or plan.
2. `superpowers:requesting-code-review`, then `superpowers:verification-before-completion`, land on `dev`, Task report.

### Trivial and questions
Do it yourself: no skills, no agents.

### Dispatch rules (override the Superpowers prompts)
- Implementers: use `backend-dev`, `backend-dev-lite` or `frontend-dev` as `subagent_type`, never `general-purpose`. Split a task that needs both Go and UI.
- Send the Superpowers implementer prompt as the task prompt; its report and commit steps override the agent's own "Reply" format.
- Do not pass `model` to our agents; their definitions set it. Review fixes go back to the same kind of agent.
- Reviewers: the Superpowers reviewer prompts and agent types as written.
- Plans are executed with `superpowers:subagent-driven-development`; do not ask which method.
- If `frontend-dev` replies `NEEDS_IMPECCABLE`, run the impeccable command yourself in the main session.
- Sync, delete, conflict and auth tasks always use `superpowers:test-driven-development`.

### Git (overrides `superpowers:using-git-worktrees` and `superpowers:finishing-a-development-branch`)
Work on a `<type>/<slug>` branch from `dev`; per-task commits are fine there. Finish by squash-merging into `dev` (D-060). No pull requests, never `main`. Post each Task report without waiting for a reply.

### Codebase questions
Use `graphify query "<question>"` before grepping. Rebuild the graph after big changes.

### Quality bar
- Minimal diffs, no new dependencies unless unavoidable, follow existing patterns.
- Every behavior change is covered by a test.
- Before finishing: build and tests pass, then a quick self-review of `git diff` for bugs, security, and leftovers.
