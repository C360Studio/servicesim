---
name: cleanup
description: >-
  Clean up after merged work: preview every finished worktree with ateam state prune, remove only what the owner
  approved with one yes, and list the sessions they leave behind. Never closes a session or removes by hand.
---

# Clean Up Finished Worktrees

Run this in the owner's session, at milestone close or whenever pickup lists finished worktrees. Every removal goes through `ateam state prune`, which also deletes the local and remote branch and keeps anything dirty, unpushed, unmerged or held by a session it cannot prove ended. Never run `git worktree remove`, `git branch -D`, `git push --delete` or `git push origin :<branch>` yourself, and never pass `--force` outside an `approve:` line the owner approved. From `.agents/protocol.md`, read § 2 step 5. If your protocol has no such numbered sections, read all of it.

## 1. Read What Is There

From the repository root, run `ateam state sync`, then `ateam state pickup` and `git worktree list`. List the agent prefixes present: branches on `claude/`, `codex/`, `gemini/` or `agy/`, and detached review checkouts named `<agent>-review-pr-<n>`. In the owner's session, cover every prefix. When an agent runs this skill outside the owner's session, it covers only its own prefix.

## 2. Preview Once

For each prefix, run `ateam state prune --dry-run --force --agent <agent>` and keep its output unchanged. `--force` here only adds what the override would lift (a finished coordinator worktree, a handoff under 30 minutes, a lease whose process exited minutes ago), each marked `would remove (forced)`; every other keep reason still holds. Each output that would remove anything ends with one `approve:` line: the label `approve: ` followed by one shell command naming those worktrees and their full commit shas, each argument single-quoted so nothing in a branch name runs.

## 3. Record the Sessions Before Removal

Removal deletes each worktree's records, so read them first. For every `would remove` worktree and every one kept as `session unverified`, run `ateam state writer --json` inside it (`cd <path> && ateam state writer --json`) and `ateam state read-handoff <agent>@<branch>` (`<agent>@HEAD` for a detached checkout). Keep the session id, the lease `state` and `reason`, any `hc_terminal_id` or `herdr_pane_id`, and the handoff's age and Goal. Call a session `ended` only when `state` is `stale` with reason `pid exited`; call every other one `unverified`, whatever its age.

## 4. Ask Once

Show the owner, in one message: every `would remove` line, with the forced ones listed separately and named as needing the override; every `kept` line with its reason; the session list from step 3; and the `approve:` lines. Ask one question: may you run exactly those `approve:` lines? A yes covers the forced lines only when your question named them. Do not ask item by item. When the owner wants to keep a worktree one line names, run no line for that prefix, never an edited one, and report it as kept on the owner's word.

## 5. Run the Approved Lines

On the owner's yes, run the command after each `approve: ` label verbatim from the repository root, quotes included, and nothing else. Prune removes only the worktrees it names at the shas it names: one that moved since the preview is kept as `moved since preview`, and one that became removable since is kept as `not in the approved preview`, which needs a new preview (step 2) and a new yes. When your host refuses one of them, do not retry it, rephrase it or remove anything another way: print each remaining command, without its label, for the owner as `! <command>`, so they can run it in this session, and stop.

## 6. Report

List what was removed, what was kept and why, and each session from step 3 as `ended` or `unverified` with its terminal or pane id, for the owner to close in their host; close none yourself. End with 1–2 lines naming what you skipped or did not check and any residual risk.
