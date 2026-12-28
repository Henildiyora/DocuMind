// File App.tsx renders DocuMind's single-screen code explorer:
// - Top bar with project name, large search box (press `/` to focus), and theme toggle.
// - Left pane showing search results while typing, or "The parts" navigation when empty.
// - Right pane showing the newcomer home screen ("What is this", "How to run",
//   "Where it starts", "The parts"), a selected part's files and main functions,
//   or syntax-highlighted code with clickable "Called by" and "Calls" lists.
// Navigation uses window.history.pushState/popstate so the browser Back button
// returns cleanly to the previously opened item with no router library.

import { useCallback, useEffect, useRef, useState } from 'react';
import { GraphView } from './GraphView';
import { highlightCode } from './highlight';

interface RunCommand {
  command: string;
  source: string;
}

interface EntryPoint {
  id?: number;
  label: string;
  kind: string;
  file: string;
  line?: number;
  detail?: string;
}

interface PartSymbol {
  id: number;
  name: string;
  kind: string;
  file: string;
  line: number;
}

interface PartItem {
  path: string;
  description: string;
  uses: string[];
  files: string[];
  functions: PartSymbol[];
}

interface OverviewData {
  project: string;
  readme_path: string;
  description: string;
  run_commands: RunCommand[];
  entry_points: EntryPoint[];
  public_symbols: PartSymbol[];
  parts: PartItem[];
}

interface SearchItem {
  type: 'symbol' | 'text';
  id: string;
  symbol: string;
  kind: string;
  file: string;
  start_line: number;
  end_line: number;
  preview: string;
}

interface EdgeItem {
  id?: number;
  symbol: string;
  file: string;
  line: number;
  confidence: 'certain' | 'likely';
}

interface SymbolData {
  id: number;
  name: string;
  kind: string;
  file: string;
  start_line: number;
  end_line: number;
  parent?: string;
  comment: string;
  code: string;
  callers: EdgeItem[];
  callees: EdgeItem[];
}

interface ChunkData {
  id: string;
  file: string;
  start_line: number;
  end_line: number;
  language: string;
  code: string;
}

type Selection =
  | { type: 'symbol'; id: string }
  | { type: 'text'; id: string }
  | { type: 'part'; path: string }
  | null;

type ThemeMode = 'system' | 'light' | 'dark';

// parseURLState restores the selected item and query string from the URL.
function parseURLState(): { selection: Selection; query: string } {
  const params = new URLSearchParams(window.location.search);
  const query = params.get('q') ?? '';
  const sym = params.get('symbol');
  if (sym) {
    return { selection: { type: 'symbol', id: sym }, query };
  }
  const chunk = params.get('chunk');
  if (chunk) {
    return { selection: { type: 'text', id: chunk }, query };
  }
  const part = params.get('part');
  if (part) {
    return { selection: { type: 'part', path: part }, query };
  }
  return { selection: null, query };
}

// buildURL encodes selection and search query into a shareable browser URL.
function buildURL(selection: Selection, query: string): string {
  const params = new URLSearchParams();
  if (query.trim()) params.set('q', query.trim());
  if (selection?.type === 'symbol') params.set('symbol', selection.id);
  if (selection?.type === 'text') params.set('chunk', selection.id);
  if (selection?.type === 'part') params.set('part', selection.path);
  const qs = params.toString();
  return qs ? `/?${qs}` : '/';
}

// basename extracts the final path segment for compact list labels.
function basename(path: string): string {
  const parts = path.split('/');
  return parts[parts.length - 1] || path;
}

export function App() {
  const initial = parseURLState();
  const [overview, setOverview] = useState<OverviewData | null>(null);
  const [query, setQuery] = useState(initial.query);
  const [results, setResults] = useState<SearchItem[]>([]);
  const [searching, setSearching] = useState(false);
  const [selection, setSelection] = useState<Selection>(initial.selection);
  const [symbolData, setSymbolData] = useState<SymbolData | null>(null);
  const [chunkData, setChunkData] = useState<ChunkData | null>(null);
  const [codeHTML, setCodeHTML] = useState('');
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [error, setError] = useState('');
  const [theme, setTheme] = useState<ThemeMode>('system');
  const [overviewTab, setOverviewTab] = useState<'overview' | 'map'>('overview');
  const [symbolTab, setSymbolTab] = useState<'code' | 'graph'>('code');
  const searchInputRef = useRef<HTMLInputElement>(null);

  // Apply explicit light/dark override on <html>; "system" delegates to CSS media query.
  useEffect(() => {
    const root = document.documentElement;
    if (theme === 'system') {
      root.removeAttribute('data-theme');
    } else {
      root.setAttribute('data-theme', theme);
    }
  }, [theme]);

  // Press `/` anywhere outside an input to focus the search box.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey) return;
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA') return;
      e.preventDefault();
      searchInputRef.current?.focus();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  // Load project overview once on startup.
  useEffect(() => {
    fetch('/api/overview')
      .then((res) => res.json())
      .then((data: OverviewData) => {
        setOverview(data);
        document.title = `DocuMind — ${data.project}`;
      })
      .catch((err) => setError(`Failed to load overview: ${err.message}`));
  }, []);

  // Keep React state in sync when the user presses browser Back or Forward.
  useEffect(() => {
    const onPopState = () => {
      const next = parseURLState();
      setSelection(next.selection);
      setQuery(next.query);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  // Debounce live search queries while typing.
  useEffect(() => {
    const trimmed = query.trim();
    if (!trimmed) {
      setResults([]);
      setSearching(false);
      return;
    }
    let cancelled = false;
    setSearching(true);
    const timer = window.setTimeout(() => {
      fetch(`/api/search?q=${encodeURIComponent(trimmed)}`)
        .then((res) => res.json())
        .then((data: { results?: SearchItem[] }) => {
          if (!cancelled) {
            setResults(data.results ?? []);
            setSearching(false);
          }
        })
        .catch(() => {
          if (!cancelled) {
            setResults([]);
            setSearching(false);
          }
        });
    }, 120);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [query]);

  // Fetch and syntax-highlight the selected symbol or text chunk.
  useEffect(() => {
    if (!selection || selection.type === 'part') {
      setSymbolData(null);
      setChunkData(null);
      setCodeHTML('');
      setError('');
      setLoadingDetail(false);
      return;
    }
    let cancelled = false;
    setLoadingDetail(true);
    setError('');

    const endpoint =
      selection.type === 'symbol'
        ? `/api/symbol?id=${encodeURIComponent(selection.id)}`
        : `/api/chunk?id=${encodeURIComponent(selection.id)}`;

    fetch(endpoint)
      .then(async (res) => {
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        return res.json();
      })
      .then(async (data) => {
        if (cancelled) return;
        if (selection.type === 'symbol') {
          const sym = data as SymbolData;
          setChunkData(null);
          setSymbolData(sym);
          const html = await highlightCode(sym.code || '', sym.file);
          if (!cancelled) setCodeHTML(html);
        } else {
          const chunk = data as ChunkData;
          setSymbolData(null);
          setChunkData(chunk);
          const html = await highlightCode(chunk.code || '', chunk.file, chunk.language);
          if (!cancelled) setCodeHTML(html);
        }
        if (!cancelled) setLoadingDetail(false);
      })
      .catch((err) => {
        if (!cancelled) {
          setSymbolData(null);
          setChunkData(null);
          setCodeHTML('');
          setError(`Could not open item: ${err.message}`);
          setLoadingDetail(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [selection]);

  // openItem updates selection and records an entry in browser history.
  const openItem = useCallback(
    (next: Selection) => {
      setSelection(next);
      window.history.pushState(null, '', buildURL(next, query));
    },
    [query],
  );

  // cycleTheme rotates System -> Light -> Dark -> System.
  const cycleTheme = () => {
    setTheme((prev) => (prev === 'system' ? 'light' : prev === 'light' ? 'dark' : 'system'));
  };

  const selectedPart =
    selection?.type === 'part' && overview
      ? overview.parts.find((p) => p.path === selection.path) ?? null
      : null;

  return (
    <div className="app">
      <header className="topbar">
        <button
          className="brand"
          type="button"
          onClick={() => {
            setQuery('');
            openItem(null);
          }}
        >
          <span className="brand-mark">DocuMind</span>
          {overview && <span className="project-name">{overview.project}</span>}
        </button>

        <div className="search-wrap">
          <input
            ref={searchInputRef}
            className="search-input"
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search functions, classes, or code…"
            aria-label="Search codebase"
          />
          {!query && <kbd className="search-kbd">/</kbd>}
        </div>

        <button className="theme-btn" type="button" onClick={cycleTheme} title="Switch theme">
          {theme === 'system' ? 'Auto' : theme === 'light' ? 'Light' : 'Dark'}
        </button>
      </header>

      <main className="layout">
        <aside className="sidebar">
          {query.trim() ? (
            <section>
              <div className="section-heading">
                <span>Results</span>
                <span className="muted">{searching ? '…' : results.length}</span>
              </div>
              {!searching && results.length === 0 && (
                <p className="empty-note">No matches for “{query.trim()}”.</p>
              )}
              <ul className="result-list">
                {results.map((item) => {
                  const active =
                    selection?.type === item.type && selection?.id === item.id;
                  return (
                    <li key={`${item.type}-${item.id}-${item.start_line}`}>
                      <button
                        type="button"
                        className={`result-item ${active ? 'active' : ''}`}
                        onClick={() => openItem({ type: item.type, id: item.id })}
                      >
                        <div className="result-top">
                          <span className="result-name">
                            {item.symbol || basename(item.file)}
                          </span>
                          <span className={`type-badge type-${item.type}`}>
                            {item.kind || item.type}
                          </span>
                        </div>
                        <div className="result-path">
                          {item.file}:{item.start_line}-{item.end_line}
                        </div>
                        {item.preview && (
                          <div className="result-preview">
                            {item.preview.split('\n').slice(0, 2).join(' ')}
                          </div>
                        )}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : overview ? (
            <div className="sidebar-nav">
              <button
                type="button"
                className={`result-item ${selection === null ? 'active' : ''}`}
                onClick={() => openItem(null)}
              >
                <div className="result-top">
                  <span className="result-name">Overview</span>
                </div>
              </button>

              <div className="section-heading" style={{ marginTop: 16 }}>
                <span>The parts</span>
                <span className="muted">{overview.parts.length}</span>
              </div>
              <ul className="result-list">
                {overview.parts.map((part) => {
                  const active =
                    selection?.type === 'part' && selection.path === part.path;
                  return (
                    <li key={part.path}>
                      <button
                        type="button"
                        className={`result-item ${active ? 'active' : ''}`}
                        onClick={() => openItem({ type: 'part', path: part.path })}
                      >
                        <div className="result-top">
                          <span className="result-name mono">{part.path}</span>
                          <span className="count-pill">{part.files.length}</span>
                        </div>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          ) : (
            <p className="empty-note">Loading overview…</p>
          )}
        </aside>

        <section className="detail">
          {error && <div className="error-banner">{error}</div>}

          {!selection && overview && !error && (
            <div className="home">
              <div className="detail-header">
                <div className="view-header-row">
                  <h1 className="home-title">{overview.project}</h1>
                  <div className="tab-bar" role="tablist" aria-label="Overview view">
                    <button
                      type="button"
                      role="tab"
                      aria-selected={overviewTab === 'overview'}
                      className={`tab-btn ${overviewTab === 'overview' ? 'active' : ''}`}
                      onClick={() => setOverviewTab('overview')}
                    >
                      Overview
                    </button>
                    <button
                      type="button"
                      role="tab"
                      aria-selected={overviewTab === 'map'}
                      className={`tab-btn ${overviewTab === 'map' ? 'active' : ''}`}
                      onClick={() => setOverviewTab('map')}
                    >
                      Architecture Map
                    </button>
                  </div>
                </div>
              </div>

              {overviewTab === 'map' ? (
                <GraphView
                  scope="overview"
                  onOpenPart={(p) => openItem({ type: 'part', path: p })}
                  onOpenSymbol={(id) => openItem({ type: 'symbol', id })}
                />
              ) : (
                <>
                  <section className="home-section">
                <h2 className="section-heading">
                  <span>What is this</span>
                  {overview.readme_path && (
                    <span className="muted mono">{overview.readme_path}</span>
                  )}
                </h2>
                <p className="home-desc">
                  {overview.description || 'No README found.'}
                </p>
              </section>

              <section className="home-section">
                <h2 className="section-heading">How to run</h2>
                {overview.run_commands.length === 0 ? (
                  <p className="empty-note">No run commands found.</p>
                ) : (
                  <ul className="cmd-list">
                    {overview.run_commands.map((rc) => (
                      <li className="cmd-item" key={`${rc.source}-${rc.command}`}>
                        <code className="cmd-text mono">{rc.command}</code>
                        <span className="source-pill mono">{rc.source}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              <section className="home-section">
                <h2 className="section-heading">Where it starts</h2>
                {overview.entry_points.length > 0 ? (
                  <ul className="entry-list">
                    {overview.entry_points.map((ep, idx) => {
                      const clickable = Boolean(ep.id && ep.id > 0);
                      return (
                        <li key={`${ep.file}-${ep.label}-${idx}`}>
                          <button
                            type="button"
                            className={`edge-item card-row ${clickable ? 'clickable' : ''}`}
                            disabled={!clickable}
                            onClick={() =>
                              clickable && openItem({ type: 'symbol', id: String(ep.id) })
                            }
                          >
                            <div className="edge-main">
                              <span className="edge-symbol">
                                {ep.label}
                                {ep.detail && (
                                  <span className="muted mono"> → {ep.detail}</span>
                                )}
                              </span>
                              <span className="edge-loc mono">
                                {ep.file}
                                {ep.line ? `:${ep.line}` : ''}
                              </span>
                            </div>
                            <span className="kind-badge">{ep.kind}</span>
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                ) : overview.public_symbols.length > 0 ? (
                  <>
                    <p className="empty-note">
                      No executable entry points found. Public functions and classes:
                    </p>
                    <ul className="entry-list">
                      {overview.public_symbols.map((sym) => (
                        <li key={sym.id}>
                          <button
                            type="button"
                            className="edge-item card-row clickable"
                            onClick={() =>
                              openItem({ type: 'symbol', id: String(sym.id) })
                            }
                          >
                            <div className="edge-main">
                              <span className="edge-symbol">{sym.name}</span>
                              <span className="edge-loc mono">
                                {sym.file}:{sym.line}
                              </span>
                            </div>
                            <span className="kind-badge">{sym.kind}</span>
                          </button>
                        </li>
                      ))}
                    </ul>
                  </>
                ) : (
                  <p className="empty-note">No entry points found.</p>
                )}
              </section>

              <section className="home-section">
                <h2 className="section-heading">The parts</h2>
                <div className="parts-grid">
                  {overview.parts.map((part) => (
                    <button
                      key={part.path}
                      type="button"
                      className="part-card"
                      onClick={() => openItem({ type: 'part', path: part.path })}
                    >
                      <div className="part-head">
                        <span className="part-path mono">{part.path}</span>
                        <span className="count-pill">{part.files.length} files</span>
                      </div>
                      <p
                        className={`part-desc ${
                          part.description === 'no description' ? 'muted' : ''
                        }`}
                      >
                        {part.description}
                      </p>
                      {part.uses.length > 0 && (
                        <div className="part-uses">
                          <span className="uses-label">Uses:</span>
                          {part.uses.map((u) => (
                            <span className="chip mono" key={u}>
                              {u}
                            </span>
                          ))}
                        </div>
                      )}
                    </button>
                  ))}
                </div>
              </section>
                </>
              )}
            </div>
          )}

          {selection?.type === 'part' && selectedPart && (
            <div className="detail-body">
              <div className="detail-header">
                <div className="detail-title-row">
                  <span className="kind-badge">part</span>
                  <h1 className="detail-title mono">{selectedPart.path}</h1>
                </div>
                <p
                  className={`home-desc ${
                    selectedPart.description === 'no description' ? 'muted' : ''
                  }`}
                >
                  {selectedPart.description}
                </p>
                {selectedPart.uses.length > 0 && (
                  <div className="part-uses">
                    <span className="uses-label">Uses:</span>
                    {selectedPart.uses.map((u) => (
                      <button
                        type="button"
                        className="chip chip-btn mono"
                        key={u}
                        onClick={() => openItem({ type: 'part', path: u })}
                      >
                        {u}
                      </button>
                    ))}
                  </div>
                )}
              </div>

              <div className="relations">
                <div className="relation-card">
                  <div className="section-heading">
                    <span>Files</span>
                    <span className="muted">{selectedPart.files.length}</span>
                  </div>
                  <ul className="file-list">
                    {selectedPart.files.map((f) => (
                      <li className="file-item mono" key={f}>
                        {f}
                      </li>
                    ))}
                  </ul>
                </div>

                <div className="relation-card">
                  <div className="section-heading">
                    <span>Main functions</span>
                    <span className="muted">{selectedPart.functions.length}</span>
                  </div>
                  {selectedPart.functions.length === 0 ? (
                    <p className="empty-note">None</p>
                  ) : (
                    <ul className="edge-list">
                      {selectedPart.functions.map((fn) => (
                        <li key={fn.id}>
                          <button
                            type="button"
                            className="edge-item clickable"
                            onClick={() =>
                              openItem({ type: 'symbol', id: String(fn.id) })
                            }
                          >
                            <div className="edge-main">
                              <span className="edge-symbol">{fn.name}</span>
                              <span className="edge-loc mono">
                                {fn.file}:{fn.line}
                              </span>
                            </div>
                            <span className="kind-badge">{fn.kind}</span>
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              </div>
            </div>
          )}

          {loadingDetail && <p className="empty-note">Loading…</p>}

          {!loadingDetail && selection?.type === 'symbol' && symbolData && (
            <div className="detail-body">
              <div className="detail-header">
                <div className="view-header-row">
                  <div className="detail-title-row">
                    <span className="kind-badge">{symbolData.kind}</span>
                    <h1 className="detail-title">
                      {symbolData.name}
                      {symbolData.parent && (
                        <span className="detail-parent"> ({symbolData.parent})</span>
                      )}
                    </h1>
                  </div>
                  <div className="tab-bar" role="tablist" aria-label="Symbol view">
                    <button
                      type="button"
                      role="tab"
                      aria-selected={symbolTab === 'code'}
                      className={`tab-btn ${symbolTab === 'code' ? 'active' : ''}`}
                      onClick={() => setSymbolTab('code')}
                    >
                      Code &amp; Lists
                    </button>
                    <button
                      type="button"
                      role="tab"
                      aria-selected={symbolTab === 'graph'}
                      className={`tab-btn ${symbolTab === 'graph' ? 'active' : ''}`}
                      onClick={() => setSymbolTab('graph')}
                    >
                      Call Graph
                    </button>
                  </div>
                </div>
                <div className="detail-path mono">
                  {symbolData.file}:{symbolData.start_line}-{symbolData.end_line}
                </div>
              </div>

              {symbolTab === 'graph' ? (
                <GraphView
                  scope="symbol"
                  symbolId={String(symbolData.id)}
                  onOpenPart={(p) => openItem({ type: 'part', path: p })}
                  onOpenSymbol={(id) => openItem({ type: 'symbol', id })}
                />
              ) : (
                <>
                  {symbolData.comment && (
                    <pre className="doc-comment">{symbolData.comment}</pre>
                  )}

                  <div
                    className="code-block"
                    style={{ counterReset: `line ${symbolData.start_line - 1}` }}
                    dangerouslySetInnerHTML={{ __html: codeHTML }}
                  />

                  <div className="relations">
                    <RelationList
                      title="Called by"
                      items={symbolData.callers}
                      onOpen={(id) => openItem({ type: 'symbol', id: String(id) })}
                    />
                    <RelationList
                      title="Calls"
                      items={symbolData.callees}
                      onOpen={(id) => openItem({ type: 'symbol', id: String(id) })}
                    />
                  </div>
                </>
              )}
            </div>
          )}

          {!loadingDetail && selection?.type === 'text' && chunkData && (
            <div className="detail-body">
              <div className="detail-header">
                <div className="detail-title-row">
                  <span className="kind-badge">{chunkData.language || 'text'}</span>
                  <h1 className="detail-title">{basename(chunkData.file)}</h1>
                </div>
                <div className="detail-path mono">
                  {chunkData.file}:{chunkData.start_line}-{chunkData.end_line}
                </div>
              </div>

              <div
                className="code-block"
                style={{ counterReset: `line ${chunkData.start_line - 1}` }}
                dangerouslySetInnerHTML={{ __html: codeHTML }}
              />
            </div>
          )}
        </section>
      </main>
    </div>
  );
}

// RelationList renders either "Called by" or "Calls" with certain/likely badges.
function RelationList({
  title,
  items,
  onOpen,
}: {
  title: string;
  items: EdgeItem[];
  onOpen: (id: number) => void;
}) {
  return (
    <div className="relation-card">
      <div className="section-heading">
        <span>{title}</span>
        <span className="muted">{items.length}</span>
      </div>
      {items.length === 0 ? (
        <p className="empty-note">None</p>
      ) : (
        <ul className="edge-list">
          {items.map((edge, idx) => {
            const clickable = Boolean(edge.id && edge.id > 0);
            return (
              <li key={`${edge.file}-${edge.line}-${edge.symbol}-${idx}`}>
                <button
                  type="button"
                  className={`edge-item ${clickable ? 'clickable' : ''}`}
                  disabled={!clickable}
                  onClick={() => clickable && onOpen(edge.id!)}
                >
                  <div className="edge-main">
                    <span className="edge-symbol">{edge.symbol}</span>
                    <span className="edge-loc mono">
                      {edge.file}:{edge.line}
                    </span>
                  </div>
                  <span className={`conf-badge conf-${edge.confidence}`}>
                    {edge.confidence}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
