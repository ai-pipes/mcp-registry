import { render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupButton } from '@/components/ui/input-group';
import { Select, SelectTrigger } from '@/components/ui/select';

/** The classes that set the element's height, under any variant (`max-md:h-11`, `data-[size=sm]:h-9`). */
const heights = (element: HTMLElement) =>
  [...element.classList].filter((c) =>
    /^(?:[\w-]+(?:\[[^\]]*\])?:)*(?:min-|max-)?(?:h|size)-/.test(c),
  );

const CASES: [name: string, element: ReactElement, height: string][] = [
  ['Button', <Button data-testid="it" className="h-8" />, 'h-8'],
  ['Button sm', <Button data-testid="it" size="sm" className="h-7" />, 'h-7'],
  ['icon Button', <Button data-testid="it" size="icon" className="size-7" />, 'size-7'],
  ['icon-sm Button', <Button data-testid="it" size="icon-sm" className="size-6" />, 'size-6'],
  ['Input', <Input data-testid="it" className="h-8" />, 'h-8'],
  ['InputGroup', <InputGroup data-testid="it" className="h-8" />, 'h-8'],
  ['InputGroupButton xs', <InputGroupButton data-testid="it" />, 'h-6'],
  ['InputGroupButton icon-xs', <InputGroupButton data-testid="it" size="icon-xs" />, 'size-6'],
  [
    'SelectTrigger',
    <Select>
      <SelectTrigger data-testid="it" className="h-8" />
    </Select>,
    'h-8',
  ],
];

// A responsive height class (`max-md:h-11`) would survive the caller's `h-8` and win on a phone.
describe('the height a caller gives a control', () => {
  it.each(CASES)('replaces every height of %s', (_name, element, height) => {
    render(element);
    const own = heights(screen.getByTestId('it')).filter((c) => !/^(?:has-|file:)/.test(c));
    expect(own).toEqual([height]);
  });
});
