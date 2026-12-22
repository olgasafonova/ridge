# Agent Instructions

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:ca08a54f -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

## Session close

- Do not commit or push without the maintainer's go-ahead.
- Never run `bd dolt push` or `bd sync`.
- After changing beads: `bd export > .beads/issues.jsonl`, check that its line count equals the total in `bd stats`, and commit the JSONL when the maintainer says to commit.
- Leave stashes and branches alone unless the maintainer asks.
<!-- END BEADS INTEGRATION -->

## CodeScene

After changing code, run `code_health_review` on the changed files. If Code Health drops, fix the issues, run the review again, and use `code_health_score` to confirm the result. Before finishing, run `pre_commit_code_health_safeguard` and only stop when it passes.
