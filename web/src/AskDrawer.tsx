// File AskDrawer.tsx renders an optional slide-over "Ask Repo" Q&A drawer
// backed by POST /api/ask. It works cleanly both with a configured local/remote
// LLM ("AI Answer") and with zero LLM configured ("Context Only").

import { useEffect, useRef, useState } from 'react';

export interface AskCitation {
  kind: 'symbol' | 'chunk';
  id: string;
  name: string;
  path: string;
  line: number;
  preview?: string;
}

export interface AskSymbolContext {
  id: number;
  name: string;
  file: string;
  line: number;
}

interface AskResponse {
  mode: 'ai' | 'context_only';
  note?: string;
  answer: string;
  model?: string;
  citations: AskCitation[];
  context_chars: number;
}

interface AskDrawerProps {
  open: boolean;
  onClose: () => void;
  activeSymbol: AskSymbolContext | null;
  onOpenCitation: (citation: AskCitation) => void;
}

export function AskDrawer({
  open,
  onClose,
  activeSymbol,
  onOpenCitation,
}: AskDrawerProps) {
  const [question, setQuestion] = useState('');
  const [dismissedSymbolId, setDismissedSymbolId] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [response, setResponse] = useState<AskResponse | null>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);

  // Re-attach context automatically whenever the user opens a different symbol.
  useEffect(() => {
    setDismissedSymbolId(null);
  }, [activeSymbol?.id]);

  // Focus the question input when opened and allow Escape anywhere to close.
  useEffect(() => {
    if (!open) return;
    const timer = window.setTimeout(() => inputRef.current?.focus(), 20);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [open, onClose]);

  if (!open) return null;

  const attachedSymbol =
    activeSymbol && dismissedSymbolId !== activeSymbol.id ? activeSymbol : null;

  const submitQuestion = async () => {
    const trimmed = question.trim();
    if (!trimmed || loading) return;

    setLoading(true);
    setError('');
    try {
      const payload: { question: string; symbol_id?: number } = {
        question: trimmed,
      };
      if (attachedSymbol) {
        payload.symbol_id = attachedSymbol.id;
      }

      const res = await fetch('/api/ask', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        const msg =
          typeof data?.error === 'string' && data.error
            ? data.error
            : `HTTP ${res.status}`;
        throw new Error(msg);
      }
      setResponse(data as AskResponse);
    } catch (err) {
      setResponse(null);
      setError(
        err instanceof Error ? err.message : 'Failed to reach /api/ask.',
      );
    } finally {
      setLoading(false);
    }
  };

  return (
    <>
      <div
        className="ask-backdrop"
        onClick={onClose}
        aria-hidden="true"
      />
      <aside
        className="ask-drawer"
        role="dialog"
        aria-modal="false"
        aria-label="Ask Repo"
      >
        <div className="ask-header">
          <div className="ask-title-row">
            <h2 className="ask-title">Ask Repo</h2>
            <span className="kind-badge">Beta</span>
          </div>
          <button
            type="button"
            className="icon-btn"
            onClick={onClose}
            aria-label="Close Ask drawer"
            title="Close (Esc)"
          >
            ×
          </button>
        </div>

        <div className="ask-body">
          <form
            className="ask-form"
            onSubmit={(e) => {
              e.preventDefault();
              void submitQuestion();
            }}
          >
            {activeSymbol && (
              <div className="ask-context-row">
                {attachedSymbol ? (
                  <span className="ask-context-chip mono" title={attachedSymbol.file}>
                    <span>Context: {attachedSymbol.name}</span>
                    <button
                      type="button"
                      className="ask-chip-close"
                      onClick={() => setDismissedSymbolId(activeSymbol.id)}
                      aria-label={`Remove ${attachedSymbol.name} context`}
                    >
                      ×
                    </button>
                  </span>
                ) : (
                  <button
                    type="button"
                    className="chip chip-btn mono"
                    onClick={() => setDismissedSymbolId(null)}
                  >
                    + Attach {activeSymbol.name}
                  </button>
                )}
              </div>
            )}

            <textarea
              ref={inputRef}
              className="ask-input"
              rows={3}
              value={question}
              onChange={(e) => setQuestion(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault();
                  void submitQuestion();
                }
              }}
              placeholder="Ask in plain English… (Enter to ask, Shift+Enter for newline)"
              aria-label="Question about this repository"
            />

            <div className="ask-form-footer">
              <span className="ask-hint muted">Esc to close</span>
              <button
                type="submit"
                className="ask-submit-btn"
                disabled={loading || !question.trim()}
              >
                {loading ? 'Searching…' : 'Ask'}
              </button>
            </div>
          </form>

          {error && <div className="error-banner">{error}</div>}

          {loading && (
            <div className="ask-loading">
              <span className="ask-spinner" aria-hidden="true" />
              <span>Gathering code context and preparing reply…</span>
            </div>
          )}

          {!loading && response && (
            <div className="ask-response">
              <div className="ask-mode-row">
                <span
                  className={`conf-badge ${
                    response.mode === 'ai' ? 'conf-certain' : 'conf-likely'
                  }`}
                >
                  {response.mode === 'ai' ? 'AI Answer' : 'Context Only'}
                </span>
                {response.model && (
                  <span className="muted mono ask-model">{response.model}</span>
                )}
              </div>

              {response.note && <p className="ask-note">{response.note}</p>}

              {response.answer && (
                <div className="ask-answer">{response.answer}</div>
              )}

              <div className="ask-citations">
                <div className="section-heading">
                  <span>Citations</span>
                  <span className="count-pill">{response.citations.length}</span>
                </div>
                {response.citations.length === 0 ? (
                  <p className="empty-note">No matching code found in the index.</p>
                ) : (
                  <ul className="ask-citation-list">
                    {response.citations.map((c) => (
                      <li key={`${c.kind}-${c.id}`}>
                        <button
                          type="button"
                          className="ask-citation-card"
                          onClick={() => onOpenCitation(c)}
                        >
                          <div className="ask-citation-top">
                            <span className="ask-citation-pill mono">
                              {c.path}:{c.line}
                            </span>
                            <span className={`type-badge type-${c.kind === 'symbol' ? 'symbol' : 'text'}`}>
                              {c.kind}
                            </span>
                          </div>
                          <div className="ask-citation-name mono">{c.name}</div>
                          {response.mode === 'context_only' && c.preview && (
                            <pre className="ask-citation-preview mono">{c.preview}</pre>
                          )}
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </div>
          )}

          {!loading && !response && !error && (
            <p className="ask-empty muted">
              Ask how a function works, where something is configured, or how two
              parts connect. Works with local Ollama or an OpenAI-compatible API,
              and falls back to grounded code snippets when none is configured.
            </p>
          )}
        </div>
      </aside>
    </>
  );
}
