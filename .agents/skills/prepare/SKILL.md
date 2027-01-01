---
name: prepare
description: >-
  Get a forge ready for the coordinator: milestones with Order: and After: lines, every open issue placed,
  Depends on: lines and current status: labels. Drafts one plan and writes it only after the owner's yes.
---

# Prepare Milestones for the Coordinator

Run this before `/coordinate`, in the owner's session. You write to GitHub or Gitea only after the owner approves one whole draft, and you never edit code, specs or `.agents/` files. From `.agents/protocol.md`, read § 1. If your protocol has no such numbered sections, read all of it.

## 1. Read Before Asking

Run `ateam state sync`, `ateam state queue-check` and `ateam state next`. List the open milestones with their descriptions, and every open issue with its milestone, labels and `Depends on:` lines (GitHub: `gh api 'repos/{owner}/{repo}/milestones?state=open'` and `gh issue list --state open --limit 500 --json number,title,milestone,labels,body`; Gitea API v1: `GET /repos/{owner}/{repo}/milestones?state=open` and `GET /repos/{owner}/{repo}/issues?state=open&type=issues`). Read the README, `openspec/specs/` and any goal the owner gave you. Read `queue.max_milestone_issues` from `.agents/ateam.json` (15 when unset). Report these preconditions and fix none of them: `main`'s latest CI run, the four standard labels (`type:epic`, `status:needs-decision`, `status:blocked`, `class:flake`, which `ateam init --github` or `ateam init --gitea` seeds), and, when the owner will launch runs, a manifest in `.agents/hosts/`.

## 2. Ask Only What You Cannot Read

Name the starting point you found: greenfield (no open issues), or a live repository (unplaced issues, or a milestone with no `Order:` line). Ask, in plain English and in one message, only what step 1 did not answer: each question offers two to four choices, one marked recommended, each with a one-line reason. Always ask whether the owner wants only the next milestone or the later ones too, chained by `After:` lines. Never ask what you can read.

## 3. Draft One Plan

Show one draft in the session, and write nothing to the forge yet:

- each milestone: its title, description, `Order: #a -> #b` (an issue still to be created as `new-1`, `new-2`), no more open issues than the limit, and `After: <title>` naming the open milestone it follows, so every ordered milestone but the first names one;
- each new issue: title, problem and Definition of Done, sized as one developer unit with one pull request;
- each existing issue placed, moved or left unplaced, with its reason;
- each `Depends on: #n` line to add, and each `status:` label to remove: a `status:blocked` issue whose `Depends on:` issues are all closed or that has none, or a `status:needs-decision` issue the draft decides. A blocker in another repository is written `Depends on: <owner>/<repo>#n`; a pasted issue link is not read and keeps the finding. ateam does not read the other issue's state, so its label is removed by hand once it closes.

Draft the next milestone in full and later ones as titles and issue lists, unless the owner asked for more. Revise the draft until the owner approves all of it with a yes.

## 4. Write on the Owner's Yes

Only after that yes, and in this order:

1. Create each new milestone (`gh api 'repos/{owner}/{repo}/milestones' -f title='<title>'`; Gitea `POST /repos/{owner}/{repo}/milestones`).
2. Create each new issue in its milestone, with its `Depends on: #n` lines in the body (`gh issue create --milestone '<title>'`; Gitea `POST /repos/{owner}/{repo}/issues` with the milestone id).
3. Move each existing issue (`gh issue edit <n> --milestone '<title>'`; Gitea `PATCH /repos/{owner}/{repo}/issues/{index}`), add its `Depends on: #n` lines as a comment, and remove the labels the draft listed.
4. Write each milestone description with `new-<k>` replaced by the created issue number, ending with `Sequence written by <agent> <YYYY-MM-DD> on the owner's approval.` (`gh api -X PATCH 'repos/{owner}/{repo}/milestones/<number>' -f description=...`; Gitea `PATCH /repos/{owner}/{repo}/milestones/{id}`).
5. Comment once on each existing issue whose milestone, order or labels changed: `Owner decision <YYYY-MM-DD> (recorded by <agent> on the owner's approval): <what changed>`. When an issue is placed in a milestone or reordered within it, start the change description with `placed in <milestone title>` and include the position if its order changed. For a label-only edit, describe the actual label change.

When a write fails, stop: tell the owner what was written and what was not, and write nothing else.

## 5. Check and Report

Run `ateam state sync`, then `ateam state queue-check`, and `ateam state next --milestone '<title>'` for each prepared milestone. A prepared milestone is ready when no finding names it or its issues and `next --milestone` names an issue. `next --milestone` ignores `After:` lines, so also read `ateam state next` for the order across milestones. Correct only a write that does not match the approved draft, and tell the owner; report every other finding unchanged. Tell the owner that `/coordinate` can start only when all of these hold:

- `main`'s latest CI run is green;
- no finding names a prepared milestone or its issues;
- every prepared milestone's `next --milestone` names an issue;
- `ateam state next` reports neither `milestone order ambiguous` nor `milestone order cycle`.

Otherwise, name each remaining blocker and tell the owner `/coordinate` waits for it. End with 1–2 lines naming what you skipped or did not check and any residual risk.
