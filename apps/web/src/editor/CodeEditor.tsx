import { defaultKeymap, history, historyKeymap } from '@codemirror/commands';
import { markdown } from '@codemirror/lang-markdown';
import { Compartment, EditorState, type Extension } from '@codemirror/state';
import {
  drawSelection,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
} from '@codemirror/view';
import { useEffect, useRef, useState } from 'react';
import { codePointName, hiddenCharacter } from '@/lib/hiddenText.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

/**
 * Editor theme on the shadcn CSS variables. Custom properties inherit into the shadow tree (and
 * follow the `dark` class on <html>); Tailwind classes do not, so the editor is styled here.
 */
const theme = EditorView.theme({
  '&': {
    color: 'var(--foreground)',
    backgroundColor: 'var(--background)',
    fontSize: '0.875rem',
    height: '100%',
  },
  // Of these two and not of the whole: under a short text the column of the numbers goes to the end,
  // and a press there is in the text.
  '.cm-content, .cm-gutter': { minHeight: '20rem' },
  '&.cm-focused': {
    outline: '2px solid var(--ring)',
    outlineOffset: '-2px',
  },
  '.cm-scroller': {
    fontFamily:
      'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace',
    lineHeight: '1.5',
  },
  '.cm-content': { caretColor: 'var(--foreground)', padding: '0.5rem 0' },
  '.cm-hidden-char': {
    border: '1px solid var(--destructive)',
    borderRadius: '0.25rem',
    padding: '0 0.125rem',
    color: 'var(--destructive)',
    fontSize: '0.75em',
  },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--foreground)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground':
    { backgroundColor: 'var(--accent)' },
  '.cm-gutters': {
    backgroundColor: 'var(--muted)',
    color: 'var(--muted-foreground)',
    borderRight: '1px solid var(--border)',
  },
  '.cm-activeLine': { backgroundColor: 'color-mix(in oklab, var(--muted) 60%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--accent)', color: 'var(--accent-foreground)' },
});

/** Every line of the text ends in CRLF; the last one may have no end. */
const isCrlf = (text: string) => text.includes('\r\n') && !/(?<!\r)\n|\r(?!\n)/.test(text);

/** The text as CodeMirror holds it: it knows one kind of line end only. */
const asHeld = (text: string) => text.replace(/\r\n?/g, '\n');

/** The focus and the cursor stay in an editor that takes no typing. */
const typing = (readOnly: boolean): Extension => [
  EditorState.readOnly.of(readOnly),
  EditorView.contentAttributes.of(readOnly ? { 'aria-readonly': 'true' } : {}),
];

/** A hidden character in the text is drawn as its code point; the document keeps the character. */
function hiddenMark(code: number): HTMLElement {
  const mark = document.createElement('span');
  mark.className = 'cm-hidden-char';
  mark.textContent = codePointName(code);
  mark.title = strings.checks.hiddenCharacter;
  return mark;
}

export interface CodeEditorProps {
  value: string;
  onChange: (value: string) => void;
  language: 'markdown' | 'text';
  /** Accessible name of the editing area (a <label> cannot point into the shadow tree). */
  label: string;
  /** Takes no typing; the focus and the cursor stay. */
  readOnly?: boolean;
  className?: string;
}

/**
 * CodeMirror 6, mounted inside an open shadow root (apps/web/CLAUDE.md "CSP": the CSP forbids `<style>`):
 * there CodeMirror injects its styles as constructable stylesheets (`adoptedStyleSheets`), not
 * `<style>` elements in the document. (An older jsdom had no `adoptedStyleSheets`: style-mod fell
 * back to a `<style>` inside the shadow root, still outside the document.)
 * It has no border: a card or `className` gives one. A text whose lines all end in CRLF keeps that.
 * Uncontrolled inside, synced with `value` when it changes from outside. `language` and `label`
 * are read on mount: give the component a `key` per opened file.
 */
export function CodeEditor({
  value,
  onChange,
  language,
  label,
  readOnly = false,
  className,
}: CodeEditorProps) {
  const hostRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const onChangeRef = useRef(onChange);
  const initialRef = useRef({ value, language, label });
  const [typingSlot] = useState(() => new Compartment());
  // The texts reported through onChange that have not come back as `value` yet, oldest first.
  const reportedRef = useRef<string[]>([]);
  const crlfRef = useRef(isCrlf(value));

  useEffect(() => {
    onChangeRef.current = onChange;
  }, [onChange]);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return undefined;
    // StrictMode mounts twice: the second mount reuses the shadow root of the first.
    const root = host.shadowRoot ?? host.attachShadow({ mode: 'open' });
    const initial = initialRef.current;
    const extensions: Extension[] = [
      lineNumbers(),
      highlightActiveLineGutter(),
      history(),
      drawSelection(),
      highlightSpecialChars({ specialChars: hiddenCharacter(), render: hiddenMark }),
      highlightActiveLine(),
      EditorView.lineWrapping,
      keymap.of([...defaultKeymap, ...historyKeymap]),
      EditorView.contentAttributes.of({ 'aria-label': initial.label }),
      theme,
      typingSlot.of(typing(false)),
      EditorView.updateListener.of((update) => {
        if (!update.docChanged) return;
        const held = update.state.doc.toString();
        const text = crlfRef.current ? held.replaceAll('\n', '\r\n') : held;
        reportedRef.current.push(text);
        onChangeRef.current(text);
      }),
    ];
    if (initial.language === 'markdown') extensions.push(markdown());
    const view = new EditorView({
      root,
      parent: root,
      state: EditorState.create({ doc: initial.value, extensions }),
    });
    viewRef.current = view;
    return () => {
      view.destroy();
      viewRef.current = null;
    };
  }, [typingSlot]);

  useEffect(() => {
    viewRef.current?.dispatch({ effects: typingSlot.reconfigure(typing(readOnly)) });
  }, [readOnly, typingSlot]);

  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    // React may render behind fast typing: an echo of the editor's own text is then older than the
    // document, and applying it would delete the characters typed since.
    const echo = reportedRef.current.indexOf(value);
    if (echo !== -1) {
      reportedRef.current.splice(0, echo + 1);
      return;
    }
    crlfRef.current = isCrlf(value);
    const current = view.state.doc.toString();
    // Line ends alone are no change: applying them would report the text as edited.
    if (current !== asHeld(value)) {
      view.dispatch({ changes: { from: 0, to: current.length, insert: value } });
      reportedRef.current = []; // `value` is already the parent's: no echo will follow
    }
  }, [value]);

  return <div ref={hostRef} data-testid="code-editor" className={cn('min-w-0', className)} />;
}
