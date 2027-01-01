---
name: design
description: >-
  Draft design.md for an OpenSpec change on the design track: file:line context, options with trade-offs,
  the adopter seam, and owner questions. Read-only on code; drafts and never rules or implements.
---

# Draft a Design

Read [the architect contract](../../contracts/architect.md) first; it names the protocol sections a design needs. Use this skill only on the `design` track (protocol § 2 step 1, Clarify); a `quick` change has no `design.md`. You draft text; the owner rules and a developer implements.

## 1. Inventory What Exists

Open every file the change touches in this session, and record each claim as `file:line` from what you opened, never from memory. Run `git log -S '<symbol>'` before calling anything dead.

## 2. Write design.md in OpenSpec's Sections

Write `openspec/changes/<id>/design.md` with the `spec-driven` sections (Context, Goals / Non-Goals, Decisions, Risks / Trade-offs, Migration Plan, Open Questions) and follow the `design` rules in `openspec/config.yaml` when present:

- **Context:** the `file:line` inventory from step 1.
- **Decisions:** each names at least two options with cost, blast radius, and what each forecloses, marks the one you recommend, plus the adopter seam: what a developer who never opened this file must know, and what happens if they do nothing.
- **Open Questions:** mark each one that needs an owner ruling and name the answer you recommend. A question that would change specs, approach, or tasks is resolved before tasks.

Open `proposal.md`'s `## Decisions you are making by approving` section with `Approving accepts the recommended option of each decision unless you name another.`, then add one bullet for each Decision naming in plain words what triggers it and what changes for the user, with no identifiers or constants; `ateam state spec-check` fails a change with a `design.md` and no such bullet.

Stay under 120 lines; `ateam state spec-check` warns past the limit.

## 3. Tie Tasks to Premises

Give each task in `tasks.md` its `file:line` premise and its acceptance check. Leave the first task's `Hold: OPEN-Q proposal awaits owner approval` in place: one approval covers `proposal.md` and `design.md`. Stop there and hand off.
