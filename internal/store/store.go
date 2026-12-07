// Package store wraps LanceDB for chunk write and ACL-filtered vector/BM25 search.
package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/apache/arrow/go/v17/arrow/array"
	"github.com/apache/arrow/go/v17/arrow/memory"
	"github.com/lancedb/lancedb-go/pkg/contracts"
	"github.com/lancedb/lancedb-go/pkg/lancedb"

	"github.com/Henildiyora/DocuMind/internal/access"
	"github.com/Henildiyora/DocuMind/internal/ingest"
)

const tableName = "chunks"

type ChunkRow struct {
	ingest.Chunk
	Embedding []float32
}

type DB struct {
	conn  contracts.IConnection
	table contracts.ITable
	dim   int
}

// Open creates or opens the chunks table at dir.
func Open(ctx context.Context, dir string, dim int) (*DB, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	conn, err := lancedb.Connect(ctx, dir, nil)
	if err != nil {
		return nil, fmt.Errorf("lancedb connect: %w", err)
	}
	names, err := conn.TableNames(ctx)
	if err != nil {
		conn.Close()
		return nil, err
	}
	var table contracts.ITable
	if has(names, tableName) {
		table, err = conn.OpenTable(ctx, tableName)
	} else {
		sch, err2 := buildSchema(dim)
		if err2 != nil {
			conn.Close()
			return nil, err2
		}
		table, err = conn.CreateTable(ctx, tableName, sch)
	}
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("table: %w", err)
	}
	return &DB{conn: conn, table: table, dim: dim}, nil
}

func (d *DB) Close() {
	if d.table != nil {
		d.table.Close()
	}
	if d.conn != nil {
		d.conn.Close()
	}
}

func buildSchema(dim int) (contracts.ISchema, error) {
	return lancedb.NewSchemaBuilder().
		AddStringField("id", false).AddStringField("doc_id", false).
		AddStringField("doc_title", false).AddStringField("section", true).
		AddStringField("text", false).
		AddInt32Field("start_char", false).AddInt32Field("end_char", false).
		AddBooleanField("g_public", false).AddBooleanField("g_engineering", false).
		AddBooleanField("g_finance", false).AddBooleanField("g_hr", false).
		AddBooleanField("g_legal", false).AddBooleanField("g_executive", false).
		AddVectorField("embedding", dim, contracts.VectorDataTypeFloat32, false).
		Build()
}

// ReplaceAll recreates the table, writes rows, and builds the FTS index.
func (d *DB) ReplaceAll(ctx context.Context, rows []ChunkRow) error {
	_ = d.conn.DropTable(ctx, tableName)
	d.table.Close()
	sch, err := buildSchema(d.dim)
	if err != nil {
		return err
	}
	table, err := d.conn.CreateTable(ctx, tableName, sch)
	if err != nil {
		return err
	}
	d.table = table
	if len(rows) == 0 {
		return nil
	}
	if err := d.add(ctx, rows); err != nil {
		return err
	}
	idx := d.table.(contracts.ITableIndexManagement)
	return idx.CreateIndexWithParams(ctx, []string{"text"}, contracts.IndexTypeFts,
		contracts.IndexParams{FtsLanguage: "English"},
		&contracts.CreateIndexOptions{Name: "text_fts", WaitTimeout: 120 * time.Second})
}

func (d *DB) add(ctx context.Context, rows []ChunkRow) error {
	schema, err := d.table.Schema(ctx)
	if err != nil {
		return err
	}
	b := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	defer b.Release()
	for _, r := range rows {
		b.Field(0).(*array.StringBuilder).Append(r.ID)
		b.Field(1).(*array.StringBuilder).Append(r.DocID)
		b.Field(2).(*array.StringBuilder).Append(r.DocTitle)
		b.Field(3).(*array.StringBuilder).Append(r.Section)
		b.Field(4).(*array.StringBuilder).Append(r.Text)
		b.Field(5).(*array.Int32Builder).Append(int32(r.StartChar))
		b.Field(6).(*array.Int32Builder).Append(int32(r.EndChar))
		flags := map[access.Group]bool{}
		for _, g := range r.Groups {
			flags[access.Group(g)] = true
		}
		for i, g := range access.AllGroups {
			b.Field(7 + i).(*array.BooleanBuilder).Append(flags[g])
		}
		if len(r.Embedding) != d.dim {
			return fmt.Errorf("row %s dim %d want %d", r.ID, len(r.Embedding), d.dim)
		}
		emb := b.Field(13).(*array.FixedSizeListBuilder)
		emb.Append(true)
		emb.ValueBuilder().(*array.Float32Builder).AppendValues(r.Embedding, nil)
	}
	rec := b.NewRecord()
	defer rec.Release()
	return d.table.Add(ctx, rec, nil)
}

type Hit struct {
	ChunkRow
	Score  float64
	Source string
}

// VectorSearch runs ACL-filtered ANN search.
func (d *DB) VectorSearch(ctx context.Context, vec []float32, user access.User, k int) ([]Hit, error) {
	rows, err := d.table.VectorSearchWithFilter(ctx, "embedding", vec, k, access.FilterSQL(user))
	if err != nil {
		return nil, err
	}
	return mapsToHits(rows, d.dim, "vector")
}

// BM25Search runs ACL-filtered full-text search.
func (d *DB) BM25Search(ctx context.Context, query string, user access.User, k int) ([]Hit, error) {
	lim := k
	rows, err := d.table.(contracts.ITableQueryV2).SelectV2(ctx, contracts.QueryConfigV2{
		Where: access.FilterSQL(user), Limit: &lim,
		FTSSearch: &contracts.FTSSearch{Column: "text", Query: query},
	})
	if err != nil {
		return nil, err
	}
	return mapsToHits(rows, d.dim, "bm25")
}

// Get returns one chunk by id if the user is allowed.
func (d *DB) Get(ctx context.Context, id string, user access.User) (ChunkRow, error) {
	lim := 1
	safe := strings.ReplaceAll(id, "'", "")
	rows, err := d.table.(contracts.ITableQueryV2).SelectV2(ctx, contracts.QueryConfigV2{
		Where: fmt.Sprintf("id = '%s' AND %s", safe, access.FilterSQL(user)), Limit: &lim,
	})
	if err != nil {
		return ChunkRow{}, err
	}
	if len(rows) == 0 {
		return ChunkRow{}, fmt.Errorf("not found")
	}
	return rowFromMap(rows[0], d.dim)
}

func mapsToHits(rows []map[string]interface{}, dim int, src string) ([]Hit, error) {
	out := make([]Hit, 0, len(rows))
	for _, m := range rows {
		r, err := rowFromMap(m, dim)
		if err != nil {
			return nil, err
		}
		score := 0.0
		if v, ok := m["_distance"].(float64); ok {
			score = -v
		}
		switch v := m["_score"].(type) {
		case float32:
			score = float64(v)
		case float64:
			score = v
		}
		out = append(out, Hit{ChunkRow: r, Score: score, Source: src})
	}
	return out, nil
}

func rowFromMap(m map[string]interface{}, dim int) (ChunkRow, error) {
	s := func(k string) string { v, _ := m[k].(string); return v }
	n := func(k string) int {
		switch v := m[k].(type) {
		case int32:
			return int(v)
		case int64:
			return int(v)
		case float64:
			return int(v)
		}
		return 0
	}
	var groups []string
	for _, g := range access.AllGroups {
		if v, _ := m["g_"+string(g)].(bool); v {
			groups = append(groups, string(g))
		}
	}
	emb := make([]float32, dim)
	switch v := m["embedding"].(type) {
	case []float32:
		emb = v
	case []interface{}:
		for i, x := range v {
			if i < dim {
				if f, ok := x.(float64); ok {
					emb[i] = float32(f)
				}
			}
		}
	}
	return ChunkRow{Chunk: ingest.Chunk{
		ID: s("id"), DocID: s("doc_id"), DocTitle: s("doc_title"), Section: s("section"),
		Text: s("text"), StartChar: n("start_char"), EndChar: n("end_char"), Groups: groups,
	}, Embedding: emb}, nil
}

func has(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
