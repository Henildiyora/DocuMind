import { useChat } from "./useChat";
import "./App.css";

const PERSONAS = ["guest", "engineer", "finance", "hr", "legal", "executive"];

export default function App() {
  const c = useChat();

  return (
    <div className="shell">
      <header className="hero">
        <p className="brand">DocuMind</p>
        <h1>Ask only what you are allowed to know.</h1>
        <p className="lede">
          Pick a persona, ask a question, and get a streamed answer with citations
          from documents that persona can access.
        </p>
      </header>

      <PersonaPicker current={c.persona?.ID} onPick={c.login} />

      <main className="grid">
        <ChatPane
          disabled={!c.persona || c.busy}
          question={c.question}
          answer={c.answer}
          busy={c.busy}
          error={c.error}
          examples={c.examples}
          onAsk={c.ask}
          onChange={c.setQuestion}
          onCite={c.setActive}
        />
        <SourcesPanel sources={c.sources} active={c.active} onPick={c.setActive} />
      </main>
    </div>
  );
}

function PersonaPicker({
  current,
  onPick,
}: {
  current?: string;
  onPick: (id: string) => void;
}) {
  return (
    <section className="personas" aria-label="Personas">
      {PERSONAS.map((id) => (
        <button
          key={id}
          type="button"
          className={current === id ? "persona on" : "persona"}
          onClick={() => onPick(id)}
        >
          {id}
        </button>
      ))}
    </section>
  );
}

function ChatPane(props: {
  disabled: boolean;
  question: string;
  answer: string;
  busy: boolean;
  error: string;
  examples: string[];
  onAsk: (q: string) => void;
  onChange: (q: string) => void;
  onCite: (n: number) => void;
}) {
  return (
    <section className="chat">
      <div className="examples">
        {props.examples.map((q) => (
          <button key={q} type="button" disabled={props.disabled} onClick={() => props.onChange(q)}>
            {q}
          </button>
        ))}
      </div>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          props.onAsk(props.question.trim());
        }}
      >
        <textarea
          rows={3}
          maxLength={500}
          placeholder={props.disabled ? "Choose a persona first" : "Ask a question"}
          value={props.question}
          disabled={props.disabled}
          onChange={(e) => props.onChange(e.target.value)}
        />
        <button type="submit" disabled={props.disabled || !props.question.trim()}>
          {props.busy ? "Thinking…" : "Ask"}
        </button>
      </form>
      {props.error && <p className="error">{props.error}</p>}
      <Answer text={props.answer} onCite={props.onCite} />
    </section>
  );
}

function Answer({ text, onCite }: { text: string; onCite: (n: number) => void }) {
  if (!text) return <p className="muted">Answer streams here.</p>;
  const parts = text.split(/(\[\d+\])/g);
  return (
    <article className="answer">
      {parts.map((p, i) => {
        const m = /^\[(\d+)\]$/.exec(p);
        if (!m) return <span key={i}>{p}</span>;
        const n = Number(m[1]);
        return (
          <button key={i} type="button" className="cite" onClick={() => onCite(n)}>
            [{n}]
          </button>
        );
      })}
    </article>
  );
}

function SourcesPanel({
  sources,
  active,
  onPick,
}: {
  sources: { n: number; id: string; title: string; text: string }[];
  active: number | null;
  onPick: (n: number) => void;
}) {
  return (
    <aside className="sources">
      <h2>Sources</h2>
      {!sources.length && <p className="muted">Cited passages appear here.</p>}
      {sources.map((s) => (
        <button
          key={s.id}
          type="button"
          className={active === s.n ? "source on" : "source"}
          onClick={() => onPick(s.n)}
        >
          <strong>
            [{s.n}] {s.title}
          </strong>
          <span>{s.text}</span>
        </button>
      ))}
    </aside>
  );
}
