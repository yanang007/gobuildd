# gobuildd

Self-hosted Go build cache for intranet CI: a `GOCACHEPROG` client (`gobuildd prog`, `cmd/gobuildd`) and an HTTP cache server (`gobuildd-server`, `cmd/gobuildd-server`) that shares the server host's own `GOCACHE`. Module: `github.com/yanang007/gobuildd`.

## Conventions

- All documents committed to the repo (specs, tickets, README, ADRs, code comments) are written in English. The exceptions are the Chinese translations of the user docs: `README.zh-CN.md` translates `README.md`, and `docs/zh-CN/` translates `docs/en/` file by file with the same paths. A change to either side must update the other in the same commit. Internal docs (`docs/adr`, `docs/research`, `docs/agents`) are English only. Generated example outputs live once under `docs/assets/` and are linked from both languages.
- One commit per ticket. Tickets are GitHub issues; reference the issue as `(#N)` at the end of the subject, e.g. `✨ feat: local-disk GOCACHEPROG client (#2)`, and add a `Closes #N` trailer so landing it on `master` closes it. Commits that span several issues (e.g. review fixes) reference each one with `Refs #N` in the body.
- Commit messages follow [gitmoji](https://gitmoji.dev): `<emoji> <type>: <summary>`, e.g. `✨` new feature, `🐛` bug fix, `✅` tests, `📝` docs, `♻️` refactor, `🔧` config, `👷` CI, `📦` build/release, `🎉` initial commit.

## Integrating a spec and tagging a release

1. Create one integration branch per spec. Independent tickets may proceed in parallel. Start a dependent ticket once the integration branch contains each same-spec blocker's commit and any blockers outside the spec are closed. Fold follow-up fixes, tests, and docs into the ticket commit, then rebase each ticket onto the current integration branch in dependency order and fast-forward the branch to include it.
2. Land code and ordinary documentation through PRs. Open one PR from the spec integration branch to `master` with `gh pr create`. Watch it with `gh pr checks <N> --watch`. If a check fails, fold the fix into the relevant ticket commit and rerun CI. Once every PR check passes on the final revision, use rebase-and-merge to preserve the individual ticket commits in a linear history on `master`. GitHub then closes the ticket issues and clears their open blocker counts.
3. After merge, wait for the `ci` workflow on the merged `master` revision to pass. Match the push run to the commit SHA. When cutting a release, the only direct-push exception is a commit containing only release documentation, including `CHANGELOG.md` as appropriate. Push that commit to `master`, then create and push the version tag on that exact documentation commit.

## Agent skills

### Issue tracker

GitHub issues on `yanang007/gobuildd`, via the `gh` CLI. A spec is a parent issue; its tickets are sub-issues with native blocked-by links. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five canonical roles (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` + `docs/adr/` at the repo root, created lazily. See `docs/agents/domain.md`.
