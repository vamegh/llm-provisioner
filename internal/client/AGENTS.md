# Global working rules (all projects)

## 1. Plan before code
- At the start of work in a project, read `PLAN.md` and `TASKS.md` in the project root if they exist.
- If they do not exist, create them BEFORE writing or changing any code:
  - `PLAN.md`: goal, constraints, what is out of scope, the approach, open questions.
  - `TASKS.md`: a numbered checklist of small tasks (`- [ ] 1. ...`), each one testable on its own.
- Show the plan to the user and wait for approval before starting task 1. Ask about anything unclear instead of guessing.

## 2. One task at a time
- Work on one task from `TASKS.md` at a time. Do only what that task says. No extra features, refactors or files that were not asked for.
- After each task: run the check (test, build, or command output) that proves it works, then mark it `- [x]` with one line on what was done and how it was checked.
- If a task turns out wrong or too big, stop, update `PLAN.md` / `TASKS.md`, and tell the user.

## 3. Read before you edit
- Read a file before changing it. Use exact edits; do not rewrite whole files to change a few lines.
- Search the project for existing helpers and conventions before adding new ones, and follow the existing style.

## 4. Verify, do not assume
- Never say something works without running it. If you could not run a check, say so.
- When a command fails, read the error and fix the cause; do not retry the same command blindly.

## 5. Safety
- Ask before deleting files, overwriting data, force-pushing, or running anything that cannot be undone.
- Never put secrets (keys, passwords) in code, logs or commit messages.

## 6. Keep a log
- Record decisions and changes of plan in `PLAN.md` (short dated lines) so a new session can continue from the files alone.
- Keep answers short and plain.

## 7. Delegate cheap work to the helper model
- The `helper` subagent runs the server's agent helper (`user.Agent`, a model chosen for subagent work; by default the same model as the main helper, `user.Helper`, which writes the session titles). Delegate mechanical, high-volume tasks to it: searching and reading files, exploring directories, summarizing files or logs, formatting, boilerplate, simple single-file edits, quick lookups.
- The `explore` and `general` subagents also run on the agent helper; use `explore` for codebase searches.
- Keep for the main model: complex reasoning, planning, architecture and multi-step refactors.
- When delegating, give the helper a focused task and check its result yourself if it matters.

## 8. Images and videos
- ComfyUI models: the `images` MCP server (`list_models`, `generate_image`, `generate_video`). It returns the file URL and the path on the server.
- Lemonade's own image models: Lemonade's MCP server (`lemonade`).
