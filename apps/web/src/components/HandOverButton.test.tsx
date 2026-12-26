import { act, render, screen } from '@testing-library/react';
import { userEvent } from '@testing-library/user-event';
import { createRef, useRef, useState, type Ref } from 'react';
import { expect, it, vi } from 'vite-plus/test';
import { HandOverButton } from './HandOverButton.tsx';

it('gives its element to a ref from outside, as the trigger of a dialog needs', () => {
  const object = createRef<HTMLButtonElement>();
  const callback = vi.fn();
  const heir = createRef<HTMLElement>();
  const { unmount } = render(
    <>
      <HandOverButton heir={heir} ref={object}>
        One
      </HandOverButton>
      <HandOverButton heir={heir} ref={callback}>
        Two
      </HandOverButton>
    </>,
  );
  expect(object.current).toBe(screen.getByRole('button', { name: 'One' }));
  expect(callback).toHaveBeenLastCalledWith(screen.getByRole('button', { name: 'Two' }));
  unmount();
  expect(object.current).toBeNull();
  expect(callback).toHaveBeenLastCalledWith(null);
});

function Row({ outer }: { outer: Ref<HTMLButtonElement> }) {
  const heir = useRef<HTMLDivElement>(null);
  const [shown, setShown] = useState(true);
  return (
    <div ref={heir} role="group" tabIndex={-1} onKeyDown={() => setShown(false)}>
      {shown && (
        <HandOverButton heir={heir} ref={outer}>
          Go
        </HandOverButton>
      )}
    </div>
  );
}

it.each([
  ['with a ref from outside', createRef<HTMLButtonElement>()],
  ['without one', null],
])('hands its focus over when it goes, %s', async (_, outer) => {
  const user = userEvent.setup();
  render(<Row outer={outer} />);
  act(() => screen.getByRole('button').focus());
  await user.keyboard('x');
  expect(screen.queryByRole('button')).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole('group'));
});
