# AGENTS.md

## GOAL
DocuMind helps a person understand a codebase they have never seen. They run
`documind .` in a Python, Go or TypeScript/JavaScript project and a page opens
in the browser. There they can search by name or plain English, see a function's
code, what calls it and what it calls, view those links as a small graph, and
find every place a value is hardcoded. It runs locally and needs no API key.

## THE REPO
https://github.com/Henildiyora/DocuMind
Your in Documents folder then go to DocuMind folder then start working.
It has changed direction over time:
- It started as a Python CLI for searching code.
- Branch `feat/documind_golang_implementation` is a Go rewrite of that CLI.
  It is NOT merged. This is our starting point. Its code is in `cmd/` and
  `internal/` (`chunker`, `indexer`, `search`, `navigation`, `store`, `cli` and
  others).
- Branch `main` was later turned into a document chat (RAG) app for company
  docs. We are dropping that, but must keep it recoverable (tagged
  `rag-platform-v1` on `origin/main`).
- Local working branch is `rebuild`, created from
  `origin/feat/documind_golang_implementation`.

## RULES
- Add explainable comments using Google standard comment format, and explain
  logic/behavior right before the logic starts so a reader can understand what
  the file and code belong to just by reading the comments.
- Do only the current task. Do not start the next one.
- Keep code simple and readable. Prefer maintained open source libraries.
- Do not write new tests unless asked.
- No new folders or abstractions unless the task needs them.
- Ask before adding a dependency, deleting files, or pushing commits.
- If something fails, report it. Do not rewrite code to work around it.
