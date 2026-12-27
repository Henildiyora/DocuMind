# DocuMind

Local code indexing and keyword search CLI written in pure Go. No API keys, no
LLM, and no C compiler required.

DocuMind parses Python, Go, JavaScript (including `.jsx`), and TypeScript
(including `.tsx`) with `gotreesitter` to split code at declaration boundaries
and stores metadata and an FTS5 trigram keyword index in SQLite under
`.documind/`. Other supported text and code files use a line-window fallback
splitter.

## Build

Requires Go 1.24+.

```bash
make build    # produces ./bin/documind (CGO_ENABLED=0)
make test     # runs unit tests
make install  # installs to ~/.local/bin (override with PREFIX=/usr/local)
```

## Commands

| Command | What it does |
|---|---|
| `documind index [path]` | Incrementally index a project (use `--rebuild` to start fresh, `--force-rehash` to ignore mtime/size). |
| `documind search <query>` | Run local keyword search over the index (`-p/--path`, `-k/--k`, `--code`). |
| `documind reset` | Delete the project's `.documind/` directory (`-p/--path`, `-y/--yes`). |

## License

MIT — see [LICENSE](LICENSE).
