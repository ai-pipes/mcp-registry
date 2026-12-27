/** For `getByText`: a command or a paragraph by all of its text, however its words are wrapped. */
export const wholeText =
  (text: string | RegExp) =>
  (_: string, element: Element | null): boolean => {
    if (!element?.matches('p, code')) return false;
    return typeof text === 'string' ? element.textContent === text : text.test(element.textContent);
  };
