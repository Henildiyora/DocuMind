// Package store owns the per-project SQLite metadata database and its FTS5
// trigram search index. It is the single source of truth for file records,
// chunk text/metadata, and full-text keyword search.
package store

import (
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/Henildiyora/DocuMind/internal/chunker"
	_ "modernc.org/sqlite" // pure-Go SQLite driver (database/sql)
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS files (
    rel_path   TEXT PRIMARY KEY,
    file_hash  TEXT NOT NULL,
    mtime      REAL NOT NULL,
    size       INTEGER NOT NULL,
    language   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS chunks (
    chunk_id    TEXT PRIMARY KEY,
    rel_path    TEXT NOT NULL,
    file_hash   TEXT NOT NULL,
    language    TEXT NOT NULL,
    start_line  INTEGER NOT NULL,
    end_line    INTEGER NOT NULL,
    symbol      TEXT NOT NULL DEFAULT '',
    symbol_kind TEXT NOT NULL DEFAULT '',
    text        TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_chunks_rel_path ON chunks(rel_path);
CREATE INDEX IF NOT EXISTS idx_chunks_file_hash ON chunks(file_hash);
CREATE INDEX IF NOT EXISTS idx_chunks_symbol ON chunks(symbol);

-- External-content FTS5 table synced with chunks via rowid so chunk text is
-- stored once. The trigram tokenizer enables substring/partial-name matching.
CREATE VIRTUAL TABLE IF NOT EXISTS chunks_fts USING fts5(
    symbol,
    rel_path,
    text,
    content='chunks',
    content_rowid='rowid',
    tokenize='trigram'
);
`

// DB wraps the SQLite connection for a project.
type DB struct {
	sql *sql.DB
}

// ChunkRow is a chunk as stored, returned by lookups and search queries.
type ChunkRow struct {
	ChunkID    string
	RelPath    string
	FileHash   string
	Language   string
	StartLine  int
	EndLine    int
	Symbol     string
	SymbolKind string
	Text       string
}

// SearchRow pairs a matched ChunkRow with its positive BM25 relevance score
// (higher is better).
type SearchRow struct {
	ChunkRow
	Score float64
}

// Open opens (creating if needed) the SQLite database at path and ensures the
// tables and FTS5 index exist.
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Enable WAL mode so reads remain responsive while indexing writes metadata.
	if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{sql: db}, nil
}

// Close closes the underlying database.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// KnownFiles returns rel_path -> FileRecord for every indexed file, used for the
// incremental mtime/size fast path.
func (d *DB) KnownFiles() (map[string]chunker.FileRecord, error) {
	rows, err := d.sql.Query("SELECT rel_path, file_hash, mtime, size, language FROM files")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]chunker.FileRecord{}
	for rows.Next() {
		var r chunker.FileRecord
		if err := rows.Scan(&r.RelPath, &r.FileHash, &r.Mtime, &r.Size, &r.Language); err != nil {
			return nil, err
		}
		out[r.RelPath] = r
	}
	return out, rows.Err()
}

// UpsertFile inserts or replaces a file record.
func (d *DB) UpsertFile(rec chunker.FileRecord) error {
	_, err := d.sql.Exec(
		"INSERT OR REPLACE INTO files (rel_path, file_hash, mtime, size, language) VALUES (?, ?, ?, ?, ?)",
		rec.RelPath, rec.FileHash, rec.Mtime, rec.Size, rec.Language,
	)
	return err
}

// DeleteFiles removes file, chunk, and FTS5 entries for the given rel_paths in
// a single transaction so the full-text index stays in sync.
func (d *DB) DeleteFiles(relPaths []string) error {
	if len(relPaths) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	for _, rel := range relPaths {
		// Remove matching entries from the external-content FTS5 index before
		// deleting the underlying chunk rows so SQLite can resolve rowids.
		if _, err := tx.Exec(
			"INSERT INTO chunks_fts(chunks_fts, rowid, symbol, rel_path, text) "+
				"SELECT 'delete', rowid, symbol, rel_path, text FROM chunks WHERE rel_path = ?",
			rel,
		); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.Exec("DELETE FROM chunks WHERE rel_path = ?", rel); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.Exec("DELETE FROM files WHERE rel_path = ?", rel); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// InsertChunks inserts chunk rows and mirrors them into chunks_fts inside a
// single transaction. Any existing row with the same chunk_id is deleted from
// both tables first so the external-content FTS5 index never accumulates stale
// entries.
func (d *DB) InsertChunks(chunks []chunker.Chunk) error {
	if len(chunks) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	delFTSStmt, err := tx.Prepare(
		"INSERT INTO chunks_fts(chunks_fts, rowid, symbol, rel_path, text) " +
			"SELECT 'delete', rowid, symbol, rel_path, text FROM chunks WHERE chunk_id = ?",
	)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer delFTSStmt.Close()

	delChunkStmt, err := tx.Prepare("DELETE FROM chunks WHERE chunk_id = ?")
	if err != nil {
		tx.Rollback()
		return err
	}
	defer delChunkStmt.Close()

	insChunkStmt, err := tx.Prepare(
		"INSERT INTO chunks " +
			"(chunk_id, rel_path, file_hash, language, start_line, end_line, symbol, symbol_kind, text) " +
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
	)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer insChunkStmt.Close()

	insFTSStmt, err := tx.Prepare(
		"INSERT INTO chunks_fts(rowid, symbol, rel_path, text) VALUES (?, ?, ?, ?)",
	)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer insFTSStmt.Close()

	for _, c := range chunks {
		if _, err := delFTSStmt.Exec(c.ID); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := delChunkStmt.Exec(c.ID); err != nil {
			tx.Rollback()
			return err
		}
		res, err := insChunkStmt.Exec(
			c.ID, c.RelPath, c.FileHash, c.Language,
			c.StartLine, c.EndLine, c.Symbol, c.SymbolKind, c.Text,
		)
		if err != nil {
			tx.Rollback()
			return err
		}
		rowID, err := res.LastInsertId()
		if err != nil {
			tx.Rollback()
			return err
		}
		if _, err := insFTSStmt.Exec(rowID, c.Symbol, c.RelPath, c.Text); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// buildFTSQuery turns raw user text into a safe FTS5 MATCH expression using the
// trigram tokenizer. Each whitespace-separated token of at least 3 runes is
// double-quoted (with internal quotes doubled) and joined with OR so multi-word
// queries match any word and quotes/symbols never cause SQL syntax errors.
func buildFTSQuery(query string) string {
	var parts []string
	for _, tok := range strings.Fields(query) {
		if utf8.RuneCountInString(tok) < 3 {
			continue
		}
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		parts = append(parts, `"`+escaped+`"`)
	}
	return strings.Join(parts, " OR ")
}

// SearchFTS runs a BM25-ranked FTS5 trigram query over symbol, rel_path, and
// text. Symbol matches are weighted highest (10.0), path matches next (5.0),
// and body text last (1.0). Because SQLite bm25() returns negative scores
// (more negative = better), the returned Score is negated so higher is better.
func (d *DB) SearchFTS(query string, limit int) ([]SearchRow, error) {
	if limit <= 0 {
		return nil, nil
	}
	matchExpr := buildFTSQuery(query)
	if matchExpr == "" {
		return nil, nil
	}
	rows, err := d.sql.Query(
		"SELECT c.chunk_id, c.rel_path, c.file_hash, c.language, c.start_line, c.end_line, "+
			"c.symbol, c.symbol_kind, c.text, -bm25(chunks_fts, 10.0, 5.0, 1.0) AS score "+
			"FROM chunks_fts "+
			"JOIN chunks c ON c.rowid = chunks_fts.rowid "+
			"WHERE chunks_fts MATCH ? "+
			"ORDER BY bm25(chunks_fts, 10.0, 5.0, 1.0) ASC "+
			"LIMIT ?",
		matchExpr, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SearchRow
	for rows.Next() {
		var r SearchRow
		if err := rows.Scan(
			&r.ChunkID, &r.RelPath, &r.FileHash, &r.Language,
			&r.StartLine, &r.EndLine, &r.Symbol, &r.SymbolKind, &r.Text,
			&r.Score,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AllChunks returns every chunk ordered by path then start line.
func (d *DB) AllChunks() ([]ChunkRow, error) {
	return d.queryChunks("ORDER BY rel_path, start_line")
}

// ChunksByIDs hydrates chunk rows for the given ids.
func (d *DB) ChunksByIDs(ids []string) (map[string]ChunkRow, error) {
	out := map[string]ChunkRow{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := d.sql.Query(
		"SELECT chunk_id, rel_path, file_hash, language, start_line, end_line, symbol, symbol_kind, text "+
			"FROM chunks WHERE chunk_id IN ("+placeholders+")",
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		out[r.ChunkID] = r
	}
	return out, rows.Err()
}

// CountChunks returns the total number of chunks.
func (d *DB) CountChunks() (int, error) {
	var n int
	err := d.sql.QueryRow("SELECT COUNT(*) FROM chunks").Scan(&n)
	return n, err
}

func (d *DB) queryChunks(clause string) ([]ChunkRow, error) {
	q := "SELECT chunk_id, rel_path, file_hash, language, start_line, end_line, symbol, symbol_kind, text FROM chunks " + clause
	rows, err := d.sql.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChunkRow
	for rows.Next() {
		r, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanChunk(rows *sql.Rows) (ChunkRow, error) {
	var r ChunkRow
	err := rows.Scan(
		&r.ChunkID, &r.RelPath, &r.FileHash, &r.Language,
		&r.StartLine, &r.EndLine, &r.Symbol, &r.SymbolKind, &r.Text,
	)
	return r, err
}
