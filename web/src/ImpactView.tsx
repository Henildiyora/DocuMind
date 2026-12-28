// File ImpactView.tsx renders the multi-hop Blast Radius ("Impact") view for a
// symbol by querying GET /api/impact?id=<id>&depth=<1..3>.
//
// It shows a compact summary header ("Changing X may affect Y symbols across Z
// files"), a hop-depth selector (1 hop | 2 hops | 3 hops), and grouped cards
// for direct and indirect callers with certain/likely pills and `via` badges.

import { useEffect, useMemo, useState } from 'react';

interface ImpactSymbol {
  id: number;
  name: string;
  kind: string;
  path: string;
  line: number;
}

interface ImpactItem {
  id: number;
  name: string;
  kind: string;
  path: string;
  line: number;
  confidence: 'certain' | 'likely';
  via_name: string;
}

interface ImpactLevel {
  hop: number;
  items: ImpactItem[];
}

interface ImpactResponse {
  symbol: ImpactSymbol;
  depth: number;
  total: number;
  levels: ImpactLevel[];
}

// hopTitle formats each grouped level card heading clearly.
function hopTitle(hop: number): string {
  if (hop === 1) return 'Direct callers (1 hop)';
  return `Indirect callers (${hop} hops)`;
}

export function ImpactView({
  symbolId,
  onOpenSymbol,
}: {
  symbolId: string;
  onOpenSymbol: (id: string) => void;
}) {
  const [depth, setDepth] = useState<1 | 2 | 3>(2);
  const [data, setData] = useState<ImpactResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');

    fetch(`/api/impact?id=${encodeURIComponent(symbolId)}&depth=${depth}`)
      .then(async (res) => {
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        return res.json() as Promise<ImpactResponse>;
      })
      .then((payload) => {
        if (!cancelled) {
          setData(payload);
          setLoading(false);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setData(null);
          setError(`Could not load impact analysis: ${err.message}`);
          setLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [symbolId, depth]);

  const fileCount = useMemo(() => {
    if (!data) return 0;
    const files = new Set<string>();
    for (const lvl of data.levels) {
      for (const item of lvl.items) {
        files.add(item.path);
      }
    }
    return files.size;
  }, [data]);

  return (
    <div className="impact-shell">
      <div className="impact-toolbar">
        <div className="impact-summary">
          {loading ? (
            <span className="muted">Computing blast radius…</span>
          ) : error ? (
            <span className="muted">Impact unavailable</span>
          ) : data && data.total > 0 ? (
            <>
              Changing <strong className="mono">{data.symbol.name}</strong> may affect{' '}
              <strong>
                {data.total} {data.total === 1 ? 'symbol' : 'symbols'}
              </strong>{' '}
              across{' '}
              <strong>
                {fileCount} {fileCount === 1 ? 'file' : 'files'}
              </strong>
            </>
          ) : data ? (
            <>
              No callers found for <strong className="mono">{data.symbol.name}</strong>
            </>
          ) : null}
        </div>

        <div className="tab-bar" role="group" aria-label="Impact depth">
          {([1, 2, 3] as const).map((d) => (
            <button
              key={d}
              type="button"
              className={`tab-btn ${depth === d ? 'active' : ''}`}
              onClick={() => setDepth(d)}
            >
              {d === 1 ? '1 hop' : `${d} hops`}
            </button>
          ))}
        </div>
      </div>

      {error && <div className="error-banner">{error}</div>}

      {!loading && !error && data && data.total === 0 && (
        <div className="relation-card">
          <p className="empty-note">
            Nothing in this index calls <span className="mono">{data.symbol.name}</span>.
          </p>
        </div>
      )}

      {!loading && !error && data && data.levels.length > 0 && (
        <div className="impact-levels">
          {data.levels.map((lvl) => (
            <div className="relation-card" key={lvl.hop}>
              <div className="section-heading">
                <span>{hopTitle(lvl.hop)}</span>
                <span className="count-pill">{lvl.items.length}</span>
              </div>
              <ul className="edge-list">
                {lvl.items.map((item) => (
                  <li key={`${lvl.hop}-${item.id}`}>
                    <button
                      type="button"
                      className="edge-item clickable"
                      onClick={() => onOpenSymbol(String(item.id))}
                    >
                      <div className="edge-main">
                        <span className="edge-symbol mono">{item.name}</span>
                        <span className="edge-loc mono">
                          {item.path}:{item.line}
                        </span>
                      </div>
                      <div className="impact-badges">
                        <span className="via-badge mono" title={`Calls ${item.via_name}`}>
                          via {item.via_name}
                        </span>
                        <span className={`conf-badge conf-${item.confidence}`}>
                          {item.confidence}
                        </span>
                      </div>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
