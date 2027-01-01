---
name: handoff
description: >-
  Checkpoint current repository work for continuation or transfer across Claude, Codex, and Gemini.
  Reconciles live git/test/hold state and emits the 5-field pickup prompt.
---

# Checkpoint and Hand Off Work

From [the shared protocol](../../protocol.md), read § 1 and § 2 step 5 (Close). If your protocol has no such numbered sections, read all of it. A handoff records current truth in shared homes (GitHub/Gitea PR/issue comments and the structured `.ateam/state.json` snapshot) without creating competing prose handoff files in the repo tree.

## 1. Reconcile the Checkpoint

Call the `ateam_state` MCP tool (`{"action": "handoff", ...}`) or run `ateam state handoff` in your checkout. When you work in a claimed worktree, add `"dir": "<worktree root>"` to the MCP call, so the handoff lands in that worktree's slot and on its PR. Give the 5 semantic fields:

- `goal`: PR/issue and the authorized outcome
- `addresses`: PR, worktree, branch, checkpoint SHA, and evidence locations
- `constraints`: Decision/hold pointers, local access limits, and write-ownership transfer status
- `done_when`: Acceptance criteria and remaining verification gates
- `checks_to_run`: Cheap reconciliation commands and remaining unrun validation

Over MCP, pass `post` explicitly: `post:false` saves a local-only checkpoint, and, when posting is authorized, `post:true` posts it as a PR comment. An omitted `post` posts. The CLI posts unless given `--no-post`. To correct a handoff, run it again: the new comment supersedes the last one, and the newest comment and the local record are what pickup and a coordinator read. `--no-post` (`post:false`) is for a local-only checkpoint, never a correction, since the pull request would keep the wrong text.

`ateam` automatically attaches the deterministic git snapshot (`branch`, `HEAD` SHA, dirty status, worktree list, active `Hold:` lines, and `// shortcut:` locations) so the next session can detect any drift.

## 2. Return the 5-Field Pickup Prompt

Output the canonical 5-field block in the conversation. When you transfer the work to another session, also post it to the draft PR:

```text
Goal: <PR/issue in hand and authorized outcome; milestone order lives in the forge (`ateam state next`), not here>
Addresses: <PR, worktree, branch, checkpoint SHA, evidence locations>
Constraints: <Decision/hold pointers, local access limits, ownership transfer status>
Done when: <Acceptance criteria and remaining boundary>
Checks to run: <Reconciliation commands and remaining validation>
```

End by instructing the next session to run `/pickup` (`ateam state pickup`).

When the review policy sets `review_launch: manual` (the default) and a code PR reaches ready-for-review, this handoff is where you stop. In `Done when`, name the PR and the reviewer runs that `ateam review request <n>` prints, so that a person or a scheduled workflow can start the reviewer.
