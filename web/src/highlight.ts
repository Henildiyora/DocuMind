// File highlight.ts lazily initializes a minimal Shiki highlighter containing
// only the 8 requested languages (Python, Go, JS, TS, JSX, TSX, Markdown, RST)
// and dual light/dark themes using the pure-JS regex engine (no WASM blob).

import { createHighlighterCore, type HighlighterCore } from 'shiki/core';
import { createJavaScriptRegexEngine } from 'shiki/engine/javascript';
import go from 'shiki/langs/go.mjs';
import javascript from 'shiki/langs/javascript.mjs';
import jsx from 'shiki/langs/jsx.mjs';
import markdown from 'shiki/langs/markdown.mjs';
import python from 'shiki/langs/python.mjs';
import rst from 'shiki/langs/rst.mjs';
import tsx from 'shiki/langs/tsx.mjs';
import typescript from 'shiki/langs/typescript.mjs';
import githubDark from 'shiki/themes/github-dark.mjs';
import githubLight from 'shiki/themes/github-light.mjs';

let highlighterPromise: Promise<HighlighterCore> | null = null;

// getHighlighter creates and caches a single Shiki highlighter instance.
function getHighlighter(): Promise<HighlighterCore> {
  if (!highlighterPromise) {
    highlighterPromise = createHighlighterCore({
      themes: [githubLight, githubDark],
      langs: [python, go, javascript, typescript, jsx, tsx, markdown, rst],
      engine: createJavaScriptRegexEngine(),
    });
  }
  return highlighterPromise;
}

// langFromFile maps a file path or language label to one of the 8 bundled
// Shiki grammar names, returning "text" when no grammar matches.
export function langFromFile(filePath: string, fallbackLang?: string): string {
  const lower = filePath.toLowerCase();
  if (lower.endsWith('.py') || lower.endsWith('.pyi')) return 'python';
  if (lower.endsWith('.go')) return 'go';
  if (lower.endsWith('.tsx')) return 'tsx';
  if (lower.endsWith('.ts')) return 'typescript';
  if (lower.endsWith('.jsx')) return 'jsx';
  if (lower.endsWith('.js') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) return 'javascript';
  if (lower.endsWith('.md') || lower.endsWith('.mdx')) return 'markdown';
  if (lower.endsWith('.rst')) return 'rst';

  if (fallbackLang) {
    const f = fallbackLang.toLowerCase();
    if (['python', 'go', 'javascript', 'typescript', 'jsx', 'tsx', 'markdown', 'rst'].includes(f)) {
      return f;
    }
  }
  return 'text';
}

// highlightCode returns HTML with dual light/dark inline CSS variables and line
// spans starting at startLine so CSS can display exact source line numbers.
export async function highlightCode(
  code: string,
  filePath: string,
  fallbackLang?: string,
): Promise<string> {
  const highlighter = await getHighlighter();
  const lang = langFromFile(filePath, fallbackLang);
  return highlighter.codeToHtml(code, {
    lang,
    themes: {
      light: 'github-light',
      dark: 'github-dark',
    },
    defaultColor: false,
  });
}
