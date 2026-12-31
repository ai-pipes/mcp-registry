// CodeMirror in jsdom: layout stubs and helpers to reach the view inside the editor's shadow root.
import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor } from '@testing-library/react';

// jsdom has no layout: CodeMirror measures text through Range rects.
const emptyRect = { x: 0, y: 0, width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 };
for (const name of ['getClientRects', 'getBoundingClientRect'] as const) {
  if (!(name in Range.prototype)) {
    Object.defineProperty(Range.prototype, name, {
      configurable: true,
      value:
        name === 'getClientRects' ? () => [] : () => ({ ...emptyRect, toJSON: () => emptyRect }),
    });
  }
}

// CodeMirror finds the selection in a shadow root with it, in Safari.
if (!('execCommand' in document)) {
  Object.defineProperty(document, 'execCommand', { configurable: true, value: () => false });
}

/** The CodeMirror view inside the (only) editor's shadow root; throws while there is none. */
function editorView(): EditorView {
  const host = screen.getByTestId('code-editor');
  const cm = host.shadowRoot?.querySelector('.cm-editor');
  const view = cm instanceof HTMLElement ? EditorView.findFromDOM(cm) : null;
  if (!view) throw new Error('no CodeMirror view');
  return view;
}

/** Waits for the editor to mount and returns its view. */
export async function findEditor(): Promise<EditorView> {
  await waitFor(() => editorView());
  return editorView();
}

/** Types `text` at the end of the document, as a user would. */
export function typeInEditor(view: EditorView, text: string): void {
  act(() => {
    view.dispatch({ changes: { from: view.state.doc.length, insert: text } });
  });
}

/** Presses Enter in the editor: unlike `typeInEditor`, a read-only editor does not take it. */
export function pressEnter(view: EditorView): void {
  act(() => view.focus());
  fireEvent.keyDown(view.contentDOM, { key: 'Enter', code: 'Enter', keyCode: 13 });
}
