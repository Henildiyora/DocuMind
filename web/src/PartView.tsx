// File PartView.tsx renders the redesigned single-column Part view:
// - Compact header card with part name, badge, description, counts, and Uses pills.
// - Collapsible file cards (expanded by default when a part has <= 3 files),
//   with symbols sorted exported/public first, then private helpers.

import { useEffect, useState } from 'react';

export interface PartSymbol {
  id: number;
  name: string;
  kind: string;
  file: string;
  line: number;
  public?: boolean;
  callers?: number;
}

export interface PartFileGroup {
  file: string;
  symbols: PartSymbol[];
}

export interface PartItem {
  path: string;
  description: string;
  uses: string[];
  files: string[];
  symbol_count: number;
  file_groups: PartFileGroup[];
  functions: PartSymbol[];
}

// shortKind maps backend symbol kinds to compact display badges.
function shortKind(kind: string): string {
  if (kind === 'function') return 'func';
  return kind || 'symbol';
}

// basename extracts the filename segment for crisp file-card titles.
function basename(path: string): string {
  const parts = path.split('/');
  return parts[parts.length - 1] || path;
}

export function PartView({
  part,
  onOpenPart,
  onOpenSymbol,
}: {
  part: PartItem;
  onOpenPart: (path: string) => void;
  onOpenSymbol: (id: string) => void;
}) {
  const groups = part.file_groups ?? [];
  const defaultOpen = groups.length <= 3;

  // Track open/closed state per file path so users can toggle individual cards
  // or expand/collapse every file at once.
  const [openFiles, setOpenFiles] = useState<Record<string, boolean>>({});

  useEffect(() => {
    const next: Record<string, boolean> = {};
    for (const fg of groups) {
      next[fg.file] = defaultOpen;
    }
    setOpenFiles(next);
    // Reset only when switching to a different part.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [part.path]);

  const toggleFile = (file: string) => {
    setOpenFiles((prev) => ({ ...prev, [file]: !prev[file] }));
  };

  const setAll = (open: boolean) => {
    const next: Record<string, boolean> = {};
    for (const fg of groups) {
      next[fg.file] = open;
    }
    setOpenFiles(next);
  };

  const totalSymbols =
    part.symbol_count || groups.reduce((acc, g) => acc + g.symbols.length, 0);
  const allOpen = groups.length > 0 && groups.every((g) => openFiles[g.file]);

  return (
    <div className="detail-body">
      <div className="part-header-card">
        <div className="view-header-row">
          <div className="detail-title-row">
            <h1 className="detail-title mono">{part.path}</h1>
            <span className="kind-badge">part</span>
          </div>
          <span className="summary-meta">
            {part.files.length} {part.files.length === 1 ? 'file' : 'files'} ·{' '}
            {totalSymbols} {totalSymbols === 1 ? 'symbol' : 'symbols'}
          </span>
        </div>

        <p
          className={`part-header-desc ${
            part.description === 'no description' ? 'muted' : ''
          }`}
        >
          {part.description}
        </p>

        {part.uses.length > 0 && (
          <div className="part-uses">
            <span className="uses-label">Uses:</span>
            {part.uses.map((u) => (
              <button
                type="button"
                className="chip chip-btn mono"
                key={u}
                onClick={() => onOpenPart(u)}
              >
                {u}
              </button>
            ))}
          </div>
        )}
      </div>

      <section className="file-groups-section">
        <div className="section-heading">
          <span>Files &amp; symbols</span>
          {groups.length > 1 && (
            <button
              type="button"
              className="text-action-btn"
              onClick={() => setAll(!allOpen)}
            >
              {allOpen ? 'Collapse all' : 'Expand all'}
            </button>
          )}
        </div>

        {groups.length === 0 ? (
          <p className="empty-note">No indexed symbols in this folder.</p>
        ) : (
          <div className="file-card-list">
            {groups.map((fg) => {
              const isOpen = Boolean(openFiles[fg.file]);
              const pubCount = fg.symbols.filter((s) => s.public).length;
              return (
                <div className="file-card" key={fg.file}>
                  <button
                    type="button"
                    className="file-card-header"
                    aria-expanded={isOpen}
                    onClick={() => toggleFile(fg.file)}
                  >
                    <span className="file-chevron" aria-hidden="true">
                      {isOpen ? '▾' : '▸'}
                    </span>
                    <span className="file-card-name mono">
                      {basename(fg.file)}
                    </span>
                    <span className="file-card-path mono muted">{fg.file}</span>
                    <span className="file-card-meta">
                      {fg.symbols.length}{' '}
                      {fg.symbols.length === 1 ? 'symbol' : 'symbols'}
                      {pubCount > 0 ? ` · ${pubCount} public` : ''}
                    </span>
                  </button>

                  {isOpen && (
                    <ul className="sym-row-list">
                      {fg.symbols.map((sym) => (
                        <li key={sym.id}>
                          <button
                            type="button"
                            className={`sym-row ${sym.public ? 'sym-public' : 'sym-private'}`}
                            onClick={() => onOpenSymbol(String(sym.id))}
                          >
                            <span className="sym-row-left">
                              <span className="sym-row-name mono">{sym.name}</span>
                              <span className="sym-row-line mono">:{sym.line}</span>
                            </span>
                            <span className="sym-row-right">
                              {sym.callers && sym.callers > 0 ? (
                                <span
                                  className="sym-caller-pill"
                                  title="Incoming certain callers"
                                >
                                  {sym.callers} {sym.callers === 1 ? 'caller' : 'callers'}
                                </span>
                              ) : null}
                              <span className="kind-badge">{shortKind(sym.kind)}</span>
                            </span>
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );
}
