import { render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { findEditor, pressEnter, typeInEditor } from '../../test/codemirror.ts';
import { CodeEditor } from './CodeEditor.tsx';

describe('CodeEditor', () => {
  it('mounts CodeMirror in an open shadow root and inserts no <style> into the document', async () => {
    const before = document.head.querySelectorAll('style').length;
    render(<CodeEditor value="# Title" onChange={() => {}} language="markdown" label="SKILL.md" />);
    const view = await findEditor();
    expect(view.state.doc.toString()).toBe('# Title');
    const host = screen.getByTestId('code-editor');
    expect(host.shadowRoot?.mode).toBe('open');
    expect(host.shadowRoot?.querySelector('.cm-editor')).not.toBeNull();
    expect(document.head.querySelectorAll('style').length).toBe(before);
    expect(document.querySelectorAll('style')).toHaveLength(0);
    // jsdom 31 has constructable stylesheets, so style-mod adopts them into the shadow root, as a
    // real browser does; an older jsdom fell back to a <style> inside the shadow root. Either way
    // the styles stay outside the document.
    expect(
      (host.shadowRoot?.adoptedStyleSheets.length ?? 0) +
        (host.shadowRoot?.querySelectorAll('style').length ?? 0),
    ).toBeGreaterThan(0);
    expect(host.shadowRoot?.querySelector('[aria-label="SKILL.md"]')).not.toBeNull();
  });

  it('draws hidden characters as code points and keeps them in the text', async () => {
    const value = 'run \u202Ethis\u200B \u{1F468}\u200D\u{1F467}';
    render(<CodeEditor value={value} onChange={() => {}} language="text" label="a.txt" />);
    const view = await findEditor();
    const marks = [...view.contentDOM.querySelectorAll('.cm-hidden-char')];
    expect(marks.map((m) => m.textContent)).toEqual(['U+202E', 'U+200B']);
    expect(view.state.doc.toString()).toBe(value);
  });

  it('a new value from outside replaces the text; typing calls onChange', async () => {
    const onChange = vi.fn();
    function Host() {
      const [value, setValue] = useState('one');
      return (
        <>
          <button type="button" onClick={() => setValue('two')}>
            replace
          </button>
          <CodeEditor value={value} onChange={onChange} language="text" label="notes.txt" />
        </>
      );
    }
    render(<Host />);
    const view = await findEditor();
    screen.getByRole('button', { name: 'replace' }).click();
    await waitFor(() => expect(view.state.doc.toString()).toBe('two'));
    onChange.mockClear();
    typeInEditor(view, '!');
    expect(onChange).toHaveBeenLastCalledWith('two!');
  });

  it('a late echo of its own text does not undo what was typed since', async () => {
    const onChange = vi.fn<(value: string) => void>();
    const editor = (value: string) => (
      <CodeEditor value={value} onChange={onChange} language="text" label="notes.txt" />
    );
    const { rerender } = render(editor(''));
    const view = await findEditor();
    typeInEditor(view, 'a');
    typeInEditor(view, 'b');
    typeInEditor(view, 'c');
    expect(onChange.mock.calls).toEqual([['a'], ['ab'], ['abc']]);
    // The parent renders behind the typing, and may skip a value.
    rerender(editor('a'));
    expect(view.state.doc.toString()).toBe('abc');
    rerender(editor('abc'));
    expect(view.state.doc.toString()).toBe('abc');
    // A text the editor reported earlier is applied when it comes from outside, as a reset does.
    rerender(editor('a'));
    expect(view.state.doc.toString()).toBe('a');
  });

  it.each([
    ['CRLF', 'a\r\nb\r\n', 'a\r\nb\r\nc\r\n'],
    ['CRLF, a byte order mark first', '\uFEFFa\r\n', '\uFEFFa\r\nc\r\n'],
    // What stands for a line end in it is not known: the editor's own is taken.
    ['mixed', 'a\r\nb\n', 'a\nb\nc\n'],
  ])('leaves a text with %s line ends as it is until it is typed in', async (_, value, typed) => {
    const onChange = vi.fn<(value: string) => void>();
    const editor = (text: string) => (
      <CodeEditor value={text} onChange={onChange} language="text" label="notes.txt" />
    );
    const { rerender } = render(editor(value));
    const view = await findEditor();
    rerender(editor(value));
    expect(onChange).not.toHaveBeenCalled();
    typeInEditor(view, 'c\n');
    expect(onChange.mock.calls).toEqual([[typed]]);
    rerender(editor(typed));
    expect(onChange).toHaveBeenCalledOnce();
  });

  it('read-only, it takes no typing and keeps the focus; then it takes it again', async () => {
    const onChange = vi.fn<(value: string) => void>();
    const editor = (readOnly: boolean) => (
      <CodeEditor
        value="one"
        onChange={onChange}
        language="text"
        label="notes.txt"
        readOnly={readOnly}
      />
    );
    const { rerender } = render(editor(false));
    const view = await findEditor();
    view.focus();
    rerender(editor(true));
    pressEnter(view);
    expect(onChange).not.toHaveBeenCalled();
    expect(view.contentDOM.getAttribute('aria-readonly')).toBe('true');
    expect(view.root.activeElement).toBe(view.contentDOM);
    rerender(editor(false));
    pressEnter(view);
    expect(onChange).toHaveBeenCalledExactlyOnceWith('\none');
    expect(await findEditor()).toBe(view);
  });
});
