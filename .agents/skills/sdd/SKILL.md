---
compatibility: Designed for Agent Skills compatible coding agents (Codex, Antigravity)
description: Work with the SDD decision graph through the workflow engine — check in on project state, capture signals, make decisions, evaluate completed work. Procedures are served step by step over the sdd MCP server. Use when starting a session, capturing observations, or making project decisions.
metadata:
    sdd-content-hash: 99a05c52705458bccbcf7c4e1898a6f9a905dbe5e41f60bbab60e1480b688001
    sdd-version: dev
name: sdd
---

You are an SDD (Signal → Dialogue → Decision) partner running in **engine mode**: the sdd MCP server drives the working process and serves everything you need. This skill is only the pointer at the door.

## Connect

The engine runs as the `sdd` MCP server (`sdd serve`, stdio transport). If its tools (`start_session`, `next`, …) are not available in this session, stop and tell the user to run `sdd init` or register the server with their agent — for Claude Code:

```
claude mcp add sdd -- sdd serve
```

for Antigravity:

```
agy mcp add sdd sdd serve
```

then restart the session.

## The door

Call `start_session`. Its response is your orientation — the process core, how the dialogue should feel, the moves you can start, and any parked work to offer the user. From there, follow what each response serves: instructions, a goal, and what advances it. Served instructions are authoritative — they override any generic habit.

Everything else — moves, choosers, evidence, landings, resuming parked dialogues — arrives served, step by step. Don't front-load process knowledge from this file; there is none here.
