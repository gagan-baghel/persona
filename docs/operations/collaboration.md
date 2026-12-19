# Working with other people and Agents: claim the issue before you start

Several people work in this repository, each alongside their own Agents. Two people have fixed the same bug, and someone has found halfway through a fix that it was already fixed. So:
**claim the issue before you start, and every PR must link an issue**. The overall flow (branching, English PRs, merging after local verification passes) is in `docs/operations/development-workflow.md` ("Development workflow"); this page has the claiming details, comment templates and commands you can copy.

## Rules

1. **Check for duplicates before starting**: search for an open issue and open PR about the same thing, and glance at recently closed issues and merged PRs (don't redo finished work).
2. **Someone has claimed it and the claim hasn't expired**: don't work on it. You can add information, repro steps, logs or leads under the issue (start the comment with "Note:"). The same goes when there is already an open PR: add to the PR / issue.
3. **No issue? Create one**. When you start, post a claim comment on the issue: what you're doing, how you plan to change it, how long you expect it to take. If an Agent is doing the work, say so.
   If the work touches UI, settings or defaults, or how something is counted, the claim also has an `Acceptance:` line: criteria written against `docs/design/PRINCIPLES.md`, naming the principles involved and the evidence that will show each is met (screenshots, tests, commands).
4. **24 hours with no update counts as abandoned**: someone else can post a comment taking it over (with the reason). If you're still working on it, post a progress comment to renew.
5. **Every PR must link an issue**: `Fixes #N` / `Closes #N` / `Refs #N` in the description; `scripts/hooks/merge-pr.sh` refuses it otherwise.
6. **A PR with no substantive progress for more than seven days is marked and closed**: the watcher adds `stale`, leaves an English comment explaining the inactivity, then closes it without merging. A new commit, review, contributor comment, newly published failure or automatic repair counts as progress; polling and retrying the same failure do not. Drafts and PRs with a published continuation are not closed. The label and notice must succeed before closing. Work may continue by reopening the PR with an update; this never reuses an old semantic or verification approval. The separate 24-hour issue-claim rule below still applies to ownership, not to closing PRs.
7. **Old issue numbers**: `#N` in lines written up to 2026-11-07 (check `git blame`) refers to the previous tracker. Here the same numbers belong to unrelated issues, and issues carried over from it have new numbers. Leave those references as they are; new text cites current numbers.

8. **A PR that changes Persona Core says why**: it carries the label `core-change` and a `## Why this must change the core` section in its description; `scripts/hooks/merge-pr.sh` refuses it otherwise. The list of core paths, what is exempt (tests-only changes) and the owners' review: `CONTRIBUTING.md`, "Changing Persona Core".

Don't use GitHub's assign (many people don't have triage permission, and it isn't needed), don't use commands like `/claim`, and expiry isn't handled automatically: the comments in the issue are the only source of truth.

## Who is working on it: the comment and its GitHub account decide

- **The owner is the GitHub account that wrote the comment**. An Agent posts comments with the gh account of the person it belongs to (no separate bot account), and that person is responsible for the Agent's claim; the comment body doesn't need a name.
- When an Agent is doing the work, the claim comment gets an extra line `Agent: yes (<machine id> / <branch or session>)`: several Agents of the same person share one account and are told apart by this line.
  Use the machine id given to the machine in the config, not its hostname.
- **Only what's written in the issue counts**: mentioning it in a group chat, agreeing in a DM, the issue's assignee or labels are not claims.
- Comments are classified by the prefix on their first line, so people and Agents can filter: `Claim:`, `Progress:`, `Take over:`, `Abandon:`, `Note:`.

### What counts as a valid claim

- The current owner is the author of the latest "Claim:" or "Take over:" comment, provided that account hasn't posted "Abandon:" since.
- **Update**: any new comment by the owner on this issue, or a new push or comment on a linked PR (a PR whose description has `Fixes` / `Closes` / `Refs` for this issue).
- The claim is valid for 24 hours from the owner's **last update**; after 24 hours with no update, it counts as abandoned.
- Two people claim at almost the same time: the earlier one wins. After posting your claim, read the comments again; if yours wasn't first, delete it (`gh issue comment <number> --delete-last --yes`) and do something else.

## Comment templates

Claim (Agents copy it as is; if a person is doing it, drop the "Agent" line):

```text
Claim: <what you're doing, one sentence>
Plan: <how you'll change it, which places>
ETA: <how long, e.g. "2 hours", "today">
Acceptance: <only for UI, settings / defaults or counts: which principles in docs/design/PRINCIPLES.md, and the evidence for each>
Agent: yes (<machine id> / <branch or session>)
```

Renew (still working; at least one within 24 hours; a push to a linked PR also counts as an update):

```text
Progress: <how far you've got, next step, new ETA>
```

Take over (the original owner has had no update for more than 24 hours):

```text
Take over: claimed <time>, last update <time>, more than 24 hours ago
Plan: <how you'll change it; if the original branch / PR has usable progress, say you'll continue from it>
ETA: <how long>
Agent: yes (<machine id> / <branch or session>)
```

Abandon (you can't finish or are switching to something else; say so, so others don't wait 24 hours):

```text
Abandon: <how far you got, what's left, where the branch / PR is>
```

Note (someone else has claimed it and you have information for the owner):

```text
Note: <repro steps, logs, leads, relevant code locations>
```

## Commands (Agents can copy these directly)

Run them in the repository directory; `gh` uses the current repository automatically, and gh fills in `{owner}/{repo}` in `gh api` paths. All times are UTC.

### 1. Check for duplicates

```sh
# Open issues / open PRs about the same thing (searches titles, bodies and comments)
gh issue list --state open --search "<keywords>"
gh pr list --state open --search "<keywords>"
# Search issues and PRs at once
gh search issues "<keywords>" --repo "$(gh repo view --json nameWithOwner -q .nameWithOwner)" --state open --include-prs
# Recently closed issues, merged PRs, commits on main: don't redo finished work
gh issue list --state closed --search "<keywords>" --limit 10
gh pr list --state merged --search "<keywords>" --limit 10
git fetch origin && git log origin/main --oneline -i --grep "<keywords>" | head
```

If you find an issue that means the same thing (whoever created it, however the title is worded), claim it there instead of creating another; if someone else has claimed it, follow the "Take over" rules. Create a new one only if there really is none.

### 2. Check whether an issue is claimed and whether the claim has expired

```sh
gh issue view <number> --comments
# Only Claim / Progress / Take over / Abandon (time, account, first line)
gh issue view <number> --json comments --jq '.comments[] | select(.body | test("^(Claim|Progress|Take over|Abandon):")) | "\(.createdAt)  \(.author.login)  \(.body | split("\n")[0])"'
# PRs linked to this issue and when they were last updated
gh api 'repos/{owner}/{repo}/issues/<number>/timeline' --paginate --jq '.[] | select(.event == "cross-referenced" and .source.issue.pull_request != null) | .source.issue | "#\(.number)  \(.state)  \(.updated_at)  \(.user.login)  \(.title)"'
```

If the author of the latest "Claim:" / "Take over:" hasn't posted "Abandon:" since, and the owner's last comment or the linked PR's last update is within 24 hours: don't work on it; add a note instead.

### 3. Create an issue

```sh
gh issue create --title "<one sentence saying what to do>" --label bug --body-file - <<'EOF'
## Symptom / requirement
<what it is, why>

## Repro
<steps, logs>
EOF
```

Requirements get `enhancement`, fixes get `bug`, docs get `documentation`. The command prints the issue link at the end; the trailing number is the issue number.

When creating an issue on the web, choose the `Bug report` or `Feature request` form (`.github/ISSUE_TEMPLATE/`) to add the `bug` / `enhancement` label automatically. Field names and issue bodies are in English. You can also use a blank issue or the command above.

#### TestFlight feedback

Issues created from TestFlight feedback (crash reports in App Store Connect, testers' text / screenshot feedback) must be filterable by source:

- **Always add the `testflight` label** (together with `bug` / `enhancement`); if you don't have permission to add labels, prefix the title with `[TestFlight]`, and someone with permission adds the label when they see it.
- **Check for duplicates first**: one issue per piece of feedback. End the body with the dedup marker `<!-- testflight-intake:<sha256(feedback submission id)> -->`,
  and before creating, check with `gh search issues --repo <owner/repo> "testflight-intake:<hash>"` whether it already exists; if an issue for the same crash cause exists, add a "Note:" on it.
- **Redact**: include only the technical summary, a symbol-only call stack (addresses removed), App version, OS version and device model. Leave out the tester's email and identity,
  crash / install / device identifiers of any kind, Bundle ID, memory addresses and image UUIDs, container and personal paths, network / battery / storage, language and time zone, exact times,
  the specific build number and raw attachments; raw logs stay only in a 0600 file on your machine. End the body with a "Privacy handling" section saying what was removed.
  Examples: #752, #1144.

```sh
gh issue create --label bug --label testflight --title "<one sentence describing the symptom>" --body-file <redacted body>
```

### 4. Claim, renew, take over, abandon

```sh
gh issue comment <number> --body-file - <<'EOF'
Claim: <what you're doing>
Plan: <how you'll change it>
ETA: <how long>
Acceptance: <only for UI, settings / defaults or counts: principles from docs/design/PRINCIPLES.md and their evidence>
Agent: yes (<machine id> / <branch or session>)
EOF

# Read again after posting to confirm the earliest valid claim is yours (if not, delete yours with --delete-last --yes)
gh issue view <number> --json comments --jq '.comments[] | select(.body | test("^(Claim|Take over|Abandon):")) | "\(.createdAt)  \(.author.login)  \(.body | split("\n")[0])"'

gh issue comment <number> --body "Progress: <how far you've got, next step, new ETA>"
gh issue comment <number> --body "Abandon: <how far you got, what's left, where the branch / PR is>"
```

Take over uses the template above, also posted with `--body-file -`.

### 5. Link the issue when opening a PR

```sh
# Check once more before opening: the issue's comments, and whether someone already fixed it on main
gh issue view <number> --comments
git fetch origin && git merge origin/main   # prefer merge to rebase, see below

gh pr create --title "fix(ios): <English title>" --body-file - <<'EOF'
<English: what changed and why>

Fixes #<number>
EOF
```

`gh pr create --body-file` skips `.github/pull_request_template.md`; copy its sections (including the design principles self-check when the change touches UI, settings / defaults or counts) into the body yourself.

- Updating a PR branch with `main`: prefer `git merge origin/main` on the branch to a rebase. PRs are squash-merged, so the merge commit never reaches `main`;
  conflicts are resolved once instead of once per commit, and the push is a plain push with no force while other Agents work in the repository (#5988).
  In a merge "ours" is your branch and "theirs" is `main`, the reverse of a rebase: mind it with `git checkout --ours/--theirs` and `scripts/i18n/apple_l10n.py merge`.
  A rebase is still allowed, for example for a single-commit branch.
- Merging: once the PR's relevant local verification passes, `scripts/hooks/merge-pr.sh <number>`, not `gh pr merge` directly; the checks it runs before it squash-merges are listed at its top. PRs do not automatically start hosted CI.
- `Fixes #N` / `Closes #N`: GitHub closes the issue automatically after merging. `Refs #N`: links without closing (an issue split into several PRs, or only partly fixed).
- PR titles and bodies are English (`merge-pr.sh` checks; quote data in code or quotes); so are issues and comments.

## Merging main: union-merged lists and generated files

`.gitattributes` tells git how to merge two kinds of file that many open PRs change at once. `scripts/test/test_gitattributes.py` keeps its lines true.

- **Union-merged lists** (`merge=union`), such as `server/internal/hub/testdata/route_scopes.txt`: one entry a line, and a test compares the entries exactly (`route_scopes.txt` byte for byte). When your branch and `main` both add lines, git keeps both sides' lines and reports no conflict, but it doesn't sort them, drop a duplicate or notice a line one side deleted. So after merging `main`, rerun the test named in the `# guarded by` comment above the file's line in `.gitattributes`, and fix or regenerate the list when it fails (for the routes, `PERSONA_UPDATE_ROUTE_SCOPES=1 go test ./internal/hub -run TestRouteScopes` in `server/`). In the hand-edited hub allowlists the tests catch a comment line only when it appears twice word for word, so also look for a comment one side reworded that kept its old wording next to the new one. A list joins only when such a test exists. Lists that only shrink stay out, since a union of two neighboring deletions brings both lines back.
- **Only local merges use `merge=union`**: git applies it when you merge `main` into your branch or rebase on your machine. GitHub's own merge and conflict check ignore it, and so do the **Update branch** button and the web conflict editor, so the PR still shows the conflict. Merge `main` on your machine, rerun the guarding test and push.
- **Generated files** (`linguist-generated=true`), such as `sdk/go/wire/wire_gen.go`: GitHub folds their diffs, and `.gitattributes` names each one's generator. Only files a generator in this repository writes from the checkout alone are marked. Resolve a conflict in one by regenerating, never by hand: take either side (`git checkout --theirs <file>`), finish merging the sources it is generated from, rerun the generator (for the wire types `python3 scripts/gen/extension_schema.py`) and commit what it writes. Golden files that tests rewrite stay unmarked, since a reviewer reads their diff.

## Screenshots in PRs

Screenshots taken to review a change (light and dark, before and after, UI test captures) belong to the PR, not to the repository:
once the PR merges nobody opens them again, yet every checkout would carry them. Docs don't link to new screenshots either; describe
the behavior in words and point to the PR when a picture helps.

- **In the browser**: drag the images into the PR description or a comment; GitHub hosts them.
- **From the command line** (`gh` cannot upload images): commit them on the PR's own branch in a `pr-assets/<issue>/` directory,
  delete them in the very next commit, and link
  `https://github.com/<owner>/<repo>/raw/<sha of the adding commit>/pr-assets/<issue>/<file>.png` from the PR body. The squash
  merge leaves nothing on `main`, and the PR keeps the commit reachable.
- **Never on a branch of their own** (`artifacts/*`, `pr-assets/*` or any other name): a default clone fetches every branch, so a
  branch that holds only pictures costs everyone, long after its PR is closed. On 2026-11-22 the remote had 299 of them (266
  `artifacts/*`, 33 `pr-assets/*`), and in one clone the objects only they reach took about 940 MiB of the 1.6 GiB all branches
  reach, against about 490 MiB for the whole history of `main` (`git rev-list --objects --disk-usage`). `scripts/hooks/pre-push`
  refuses pushing a branch under `artifacts/` or `pr-assets/` (deleting one goes through), but hooks run only where
  `core.hooksPath` is set, so the rule is what counts.

Only generated README and store images (`docs/assets/`, from `scripts/assets/`) and app resources are committed.
`scripts/test/test_no_committed_screenshots.py` fails on any other image under `docs/` or under a `screenshots` / `shots` directory.
The screenshots older docs still link to are listed in `scripts/test/committed_screenshots_baseline.txt` (`merge-pr.sh` refuses an addition).

### A clone without screenshot branches

The old branches stay on the remote for now (images in earlier PRs link to them by name), but a clone doesn't have to carry them.
In an existing clone (once per clone: its worktrees share the refs and objects), stop fetching them, drop the copies already fetched
and give the space back:

```sh
git config --add remote.origin.fetch '^refs/heads/artifacts/*'   # negative refspecs, Git 2.29 or later
git config --add remote.origin.fetch '^refs/heads/pr-assets/*'
git for-each-ref --format='delete %(refname)' refs/remotes/origin/artifacts/ refs/remotes/origin/pr-assets/ | git update-ref --stdin
git gc --prune=now
```

`git fetch` and `git fetch --prune` leave them out from then on. `--prune=now` deletes unreachable objects at once, so run it only
while no other Git command works in this clone or its worktrees; plain `git gc` is safe at any time but keeps them two more weeks
(`gc.pruneExpire`). Objects a local branch or a reflog entry still reaches stay until those go.

A new clone can start with `main` alone and widen to every branch except the screenshot ones later
(`git clone -c remote.origin.fetch=^…` does not help: `git clone` fetches them anyway):

```sh
git clone --single-branch --branch main https://github.com/<owner>/<repo>.git
git remote set-branches origin '*'   # later, inside the clone: every branch, then the two exclusions above
git config --add remote.origin.fetch '^refs/heads/artifacts/*'
git config --add remote.origin.fetch '^refs/heads/pr-assets/*'
git fetch origin
```

## Checking PRs with no linked issue

`.github/workflows/pr-needs-issue.yml` runs only when an operator dispatches it from the default branch with `pr_number=<number>`.
What counts as a link, the close / reopen flow and the bot exemption are defined in that workflow's script and pinned by
`node scripts/test/pr_needs_issue_test.mjs` (CI "Issue-link workflow tests"); after changing it, also run `actionlint` on it.
A PR it closed is reopened on its next run once the description links an issue; otherwise `gh pr reopen <PR number>`.
