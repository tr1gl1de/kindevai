---
name: orchestrate
description: Run the backlog with parallel subagents — a planner picks conflict-free waves, task-executor agents implement KIN tasks in their own worktrees at the same time, the main session only dispatches and keeps its context near zero. Use for "работай по бэклогу", "делай задачи параллельно", "/orchestrate", "/orchestrate KIN-12 KIN-15", "/orchestrate plan", or any request to plan or run several tasks.
argument-hint: "[plan | KIN-<n> … | epic \"<goal>\"] [max=<N>]"
---
# Orchestrate ($ARGUMENTS)

The main session is a dispatcher. It does **not** read code, KB articles, CI logs or diffs and does not reason about
implementation — subagents do. It keeps only a short list: task → agent → status. Owner pre-approval from `/task`
applies (no waiting between tasks). Default `max=3` parallel task agents.

## Modes
- `plan` — spawn `planner`; show its waves to the owner; stop.
- `epic "<goal>"` — spawn `planner` with `create`: split the goal into KIN issues with criteria and estimates, return
  waves. Then run them as below.
- `KIN-a KIN-b …` — skip planning for these IDs; run them (still ask `planner` for a quick overlap check if >1).
- no argument — plan the next waves from the backlog and run them until the backlog's ready tasks are done.

## Loop
1. **Plan**: `Agent(subagent_type: planner, prompt: "max=<N>. <mode/IDs>. Exclude in flight: <IDs running>.")`.
   Take only Wave 1. Tasks listed as blocked go to the final report.
2. **Dispatch**: in ONE message, spawn one `task-executor` per Wave-1 task with `run_in_background: true`:
   prompt = `KIN-n, slug <slug>. Follow .claude/agents/task-executor.md. Scratch folder: <scratchpad>/KIN-n/.`
   Never two agents on the same task; never exceed `max` running.
3. **Wait**: do nothing until a completion notification arrives (no polling, no sleep loops).
4. **On each report**: record `KIN-n — PR #x merged / failed — one line`. If it failed or left dev CI red, spawn one
   `task-executor` (or `general-purpose`) with the report to fix it before dispatching more. Otherwise fill the free
   slot: re-run step 1 with the in-flight list (dev has moved, so the plan may change), dispatch the next task.
5. **Finish** when the planner returns no ready tasks: spawn `general-purpose` once to run
   `./scripts/task-worktree.sh --prune --dry-run` then `--prune` from the main checkout (only when no task agent is
   running) and update the progress memory if one exists; report to the owner ≤10 lines: done (PRs), failed,
   blocked/needs owner, follow-ups created.

## Rules
- Stop and ask the owner only for what `/task` lists (main/master, prod secrets, deleting YouTrack data, a blocking spec
  contradiction) or when two consecutive fixes of the same failure did not help.
- Releases (`dev` → `main` PR) are not part of the loop; only on the owner's request.
- A single small task the owner names directly may still use `/task` inline; anything with ≥2 tasks or planning goes here.
