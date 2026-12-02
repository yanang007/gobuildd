# gobuildd

Self-hosted Go build cache for intranet CI: a `GOCACHEPROG` client (`gobuildd prog`, `cmd/gobuildd`) and an HTTP cache server (`gobuildd-server`, `cmd/gobuildd-server`) that shares the server host's own `GOCACHE`. Module: `github.com/yanang007/gobuildd`.

## Conventions

- All documents committed to the repo (specs, tickets, README, ADRs, code comments) are written in English. The exceptions are the Chinese translations of the user docs: `README.zh-CN.md` translates `README.md`, and `docs/zh-CN/` translates `docs/en/` file by file with the same paths. A change to either side must update the other in the same commit. Internal docs (`docs/adr`, `docs/research`, `docs/agents`) are English only. Generated example outputs live once under `docs/assets/` and are linked from both languages.
- One commit per ticket. Tickets are GitHub issues; reference the issue as `(#N)` at the end of the subject, e.g. `✨ feat: local-disk GOCACHEPROG client (#2)`, and add a `Closes #N` trailer so landing it on `master` closes it. Commits that span several issues (e.g. review fixes) reference each one with `Refs #N` in the body.
- Keep history linear: rebase or fast-forward, never merge commits. Before starting any work, `git fetch`; if the branch is behind `origin/master`, rebase onto it. Never pull with a merge. Before delivery (push/PR), clean the branch up: linearize any merges, and squash follow-up test/docs/fix commits into the ticket commit they belong to, so each ticket is exactly one commit.
- Only docs-only commits (gitmoji `📝`, touching only Markdown files or `docs/`) may be pushed straight to `master`. Code, CI and config always land through a PR.
- Each release has an integration branch `integration/vX.Y.Z`, cut from `master`. Each spec of the release gets a branch `spec/<N>-<slug>` (N is the spec issue) cut from the integration branch, with exactly one commit per ticket, and lands through one PR from the spec branch to the integration branch, so every spec runs the full CI. Once every spec has landed, one final PR goes from the integration branch to `master`. All of these PRs land with rebase-and-merge. Agents push the branches, open the PRs with `gh pr create`, and watch CI with `gh pr checks <N> --watch`. Once every check is green, the agent merges a spec PR into the integration branch itself with `gh pr merge <N> --rebase`, so each spec passes integration testing before the next one builds on it. The final PR to `master` is the deliverable, and only the maintainer merges it. CI is a gate: the next step (merging, starting the next spec, reporting done) waits until every check is green. On a red check, fix it on the branch, keeping one commit per ticket, and watch again.
- Each ticket is implemented by a subagent in its own worktree as one commit, then rebased onto its spec branch. The main session only dispatches, reviews, rebases, opens the PRs, watches CI and merges spec PRs; it does not edit implementation code. Review findings go back to the same subagent and are squashed into that ticket's commit.
- Release: once the final PR has merged and CI on `master` is green, push `📝 docs: release CHANGELOG vX.Y.Z` to `master` (CHANGELOG and other release docs, en and zh-CN where applicable), create an annotated tag `vX.Y.Z` on that commit, and push the tag. The tag triggers the release workflow.
- Commit messages follow [gitmoji](https://gitmoji.dev): `<emoji> <type>: <summary>`, e.g. `✨` new feature, `🐛` bug fix, `✅` tests, `📝` docs, `♻️` refactor, `🔧` config, `👷` CI, `📦` build/release, `🎉` initial commit.

## Agent skills

### Issue tracker

GitHub issues on `yanang007/gobuildd`, via the `gh` CLI. A spec is a parent issue; its tickets are sub-issues with native blocked-by links. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five canonical roles (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` + `docs/adr/` at the repo root, created lazily. See `docs/agents/domain.md`.
