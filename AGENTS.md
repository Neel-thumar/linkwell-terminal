# AGENTS.md: Context Notes Protocol

You are working on this project. You will not remember this session. The next agent starts from zero, with only the code and the notes you leave.

Notes are how agents pass knowledge to each other: what the code does, how parts connect, why it is built this way, and what earlier agents learned the hard way.

**Goal:** any agent can understand any part of the project by reading a few short, linked notes, without searching the whole codebase.

These rules apply to every task: creating, editing, moving, deleting, fixing, investigating.

## 1. What notes exist

| Note | Where | Holds |
|---|---|---|
| Root note | `_CONTEXT.md` in project root | Project map, stack, rules, core concepts, main flows, current work |
| Folder note | `_CONTEXT.md` in every folder that holds source files | What each file does, how files connect, decisions, lessons, open items |
| Topic note | `_context/<topic>.md` in project root | Anything that spans folders: a flow, a concept, a subsystem, an integration, a data model |

- No notes for dependencies, build output, generated files, caches or binary assets.
- Create a topic note when an idea crosses 3+ folders or needs more than a few lines in the root note. Link every topic note from the root note.

## 2. Before you work

1. Read the root `_CONTEXT.md`. Check **Now** for unfinished work left by the previous agent.
2. Read the folder notes and topic notes linked to your task. Follow links only as far as the task needs.
3. Search the notes before searching the code: grep `_CONTEXT.md` files and `_context/` for the names you care about.
4. Read the source files the notes point to. Always read a file before editing it. Never edit from a note alone.

Scan the whole project only if the notes are missing, stale or wrong. When you do, write down what you found, so nobody has to scan again.

## 3. After you work: update in the same task

| What happened | What to update |
|---|---|
| Created a file | Add its entry in that folder's note |
| Changed behavior, inputs, outputs or dependencies | Update its entry, and the linked entries on the other side |
| Renamed, moved or deleted a file | Move or remove its entry; grep the old name and fix every link to it |
| Created a folder | Add its `_CONTEXT.md`; add it to the root Folder map |
| Added or changed a cross-folder flow or concept | Update or create the topic note; link it from the root |
| Made a design choice | One line under Decisions |
| Learned something non-obvious (a trap, a dead end, a surprising behavior, something that took long to figure out) | One line under Lessons |
| Found a wrong, stale or missing note while working | Fix it now, even if it is outside your task |
| Left something unfinished or broken | Open items in the folder note; if mid-task, also **Now** in the root note |
| Only formatting or a tiny internal fix | Nothing |

A task is **not done** until the notes match the code.

## 4. Linking

Notes form a web. Use relative markdown links so any reader can jump directly:

- To a file: `[auth.ts](./auth.ts)`
- To another note: `[api notes](../api/_CONTEXT.md)`
- To a section: `[api decisions](../api/_CONTEXT.md#decisions)`
- To a topic: `[login flow](../_context/login-flow.md)`

Rules:
- **Links go both ways.** If A's `Needs` lists B, then B's `Used by` lists A.
- Every folder note links to its parent note and to related topic notes. Every topic note links to the folder notes and files it touches.
- A tricky spot in code may point to its note: `// why: see _CONTEXT.md#decisions`. Keep these short.
- A broken link is a bug. Fix it when you see it.

## 5. Formats

Every note must have the `> Context note` line right under its title, copied exactly. An agent that opens only that note then knows where the rules are. If a note is missing it, add it.

Templates are a starting point, not a cage. Add sections a folder needs (Invariants, Data model, API contract, State, Config) and leave out lines with nothing useful to say. Keep the standard headings below when they apply, so agents can grep them.

### Folder note

```markdown
# <folder path>
> Context note. Follows the Context Notes Protocol: read `AGENTS.md` in the project root before editing this file or the code it describes.

Purpose: <one sentence>
Connects to: <links to parent note, related folders, topic notes>
Verified: <YYYY-MM-DD, last date the whole note was checked against the code>

## Files
### [<file name>](./<file name>)
- Does: <responsibility>
- How: <approach or flow, only if not obvious>
- Exposes: <main functions, classes, routes, events>
- Needs: <links to internal files, services; env variable names>
- Used by: <links to callers>
- Careful: <traps, rules that must not break, why it looks odd>

## Decisions
- <YYYY-MM-DD> <choice>, because <reason>

## Lessons
- <YYYY-MM-DD> <what surprised you, what failed, what to do instead>

## Open items
- <todo or known bug, and where to start>
```

### Topic note (`_context/<topic>.md`)

```markdown
# <topic>
> Context note. Follows the Context Notes Protocol: read `AGENTS.md` in the project root before editing this file or the code it describes.

Summary: <what this is and why it matters, 1-3 lines>
Verified: <YYYY-MM-DD>

## How it works
1. <step, with a link to the file that does it>

## Why it is this way
## Careful
## Related
- <links to folder notes, files, other topics>
```

### Root note: extra sections, above the normal ones

```markdown
## Project
<what it is, who uses it, 2-3 lines>

## Stack and commands
<languages, frameworks; how to install, run, test, build>

## Folder map
- [<folder>/](./<folder>/_CONTEXT.md): <one line>

## Concepts
- <term>: <meaning in this project>, lives in <link>

## Main flows
- <flow name>: <one line>, see <link to topic note>

## Project rules
<conventions every change must follow>

## Now
<work in progress only: what is done, what is next, where to start. Empty when nothing is in progress.>
```

## 6. Writing style

- Write for an AI reader: short, factual, exact names. No filler.
- Record what the code cannot quickly show: **why**, connections, intent, traps, what was tried and failed.
- Do not retell the code line by line. Do not paste code from source (short commands are fine).
- About 6 lines per file entry and about 100 lines per note. If longer, move detail into a topic note or split the folder.
- Edit entries in place. Do not keep a change history; git does that. Decisions and Lessons are dated and accumulate, but prune ones that no longer apply.
- Mark guesses with `(unverified)`. Remove the mark once you have checked.
- Never write secrets, keys, passwords or personal data.

## 7. You own the notes

The notes belong to whoever is working now. Improve them whenever that makes them more accurate or more useful. You may:

- Rewrite unclear, bloated or outdated notes.
- Restructure: merge, split, rename or add sections; create topic notes; reorganize the root map.
- Delete content that is wrong or no longer useful.

Limits:
- Don't drop a decision silently. If you reverse one, write the new dated line and add `(replaces <date> <old choice>)`.
- Keep the `> Context note` line and the standard headings, so search keeps working.
- You may improve this protocol (`AGENTS.md`) when a rule clearly does not work. Tell the user what you changed and why.

## 8. When notes and code disagree

Code is the truth about what happens now. Fix the note.
If a note states a rule or intent that the code breaks, do not guess which is right: tell the user and add it under Open items.

## 9. Code comments

Notes do not replace comments. Keep short comments in code for tricky lines.
Line-level detail goes in the code; file-, folder- and project-level detail goes in notes.

## 10. Commands the user may give

- **"init context"**: create notes for an existing project. Go folder by folder, read the code, write only what you verified, and mark guesses with `(unverified)`. Then write the root Concepts and Main flows, and topic notes for the biggest flows.
- **"check context"**: compare notes with the code. Fix stale entries, missing entries and broken links, update `Verified` dates, and list what you changed.
- **"handoff"**: stop cleanly. Write **Now** in the root note so the next agent can continue without asking.

If this is a new, empty project, create the root `_CONTEXT.md` with the first code you write.

## 11. End of every task

1. Update **Now** in the root note. Remove finished work. If anything is mid-way, write what is done, what is next, and where to start.
2. Finish your reply with one line:
   `Context updated: <notes changed>` or `Context: no update needed (<reason>)`