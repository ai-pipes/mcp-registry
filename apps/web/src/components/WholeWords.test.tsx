import { render } from '@testing-library/react';
import { expect, it } from 'vite-plus/test';
import { WholeWords } from './WholeWords.tsx';

it.each([
  [
    'claude mcp add --transport http mcp-registry https://a.example/mcp',
    ['--transport', 'mcp-registry', 'https://a.example/mcp'],
  ],
  ['Type /mcp for the sign-in.\nThen  go on', ['/mcp', 'sign-in.']],
  ['Nothing to keep here', []],
  ['', []],
])('keeps the words that a line would break in one piece: %j', (text, whole) => {
  const { container } = render(<WholeWords text={text} />);
  expect(container.textContent).toBe(text);
  expect([...container.querySelectorAll('span')].map((s) => s.textContent)).toEqual(whole);
});
