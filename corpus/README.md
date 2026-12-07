# Demo corpus

About **495** markdown documents across ACL folders (`public`, `engineering`, `finance`, `hr`, `legal`, `executive`).  
After chunking (`./bin/ingest -dry-run`) this yields about **14k** chunks (spec target ≈9k).

## License / honesty

These files are **synthetic demo text** written for permission-aware RAG testing.  
They are **not** scraped private company data. Restricted folders include canary tokens such as `CANARY-FIN-7731` so permission eval can detect leaks.

A later pass can replace sections with **public, permissively licensed** handbooks/docs and keep attribution here. Until then, treat this corpus as demo-only.

## Groups

Mapped in `groups.yaml`. Example: `finance/` → `finance` only; `public/` → `public`.
