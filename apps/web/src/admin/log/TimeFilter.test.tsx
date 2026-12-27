import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { ListFilters } from '@/components/ListFilters.tsx';
import { renderWithApp } from '../../../test/setup.ts';
import type { TimeChoice } from './logTime.ts';
import { TimeFilter } from './TimeFilter.tsx';

const ANY: TimeChoice = { time: '', from: '', to: '' };
const DATES: TimeChoice = { ...ANY, time: 'dates' };
const EXACT = {
  time: 'dates',
  from: '2026-12-01T09:00:30.000Z',
  to: '2026-12-02T18:00:10.000Z',
} as const;

beforeEach(() => {
  vi.stubEnv('TZ', 'UTC');
});
afterEach(() => {
  vi.unstubAllEnvs();
});

function renderTime(initial: TimeChoice) {
  const onChange = vi.fn<(choice: TimeChoice) => void>();
  let go!: (choice: TimeChoice) => void;
  function Page() {
    const [value, setValue] = useState(initial);
    go = setValue;
    return (
      <ListFilters
        filters={[]}
        active={value.time !== ''}
        onClear={() => {
          setValue(ANY);
        }}
      >
        <TimeFilter
          value={value}
          onChange={(choice) => {
            onChange(choice);
            setValue(choice);
          }}
        />
      </ListFilters>
    );
  }
  return {
    ...renderWithApp(<Page />),
    onChange,
    go: (choice: TimeChoice) => act(() => go(choice)),
  };
}

const field = (name: 'From' | 'To') => screen.getByLabelText<HTMLInputElement>(name);
const type = (name: 'From' | 'To', value: string) =>
  fireEvent.change(field(name), { target: { value } });

describe('TimeFilter', () => {
  it('offers the times, and the date fields only for "Choose dates"', async () => {
    const { user, onChange } = renderTime(ANY);
    const select = screen.getByRole('combobox', { name: 'Time' });
    expect(within(select).getByText('Any time')).toBeTruthy();
    expect(screen.queryByLabelText('From')).toBeNull();
    await user.click(select);
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual([
      'Any time',
      'Last 24 hours',
      'Last 7 days',
      'Choose dates',
    ]);
    await user.click(screen.getByRole('option', { name: 'Choose dates' }));
    expect(onChange).toHaveBeenLastCalledWith(DATES);
    expect([field('From').value, field('To').value]).toEqual(['', '']);

    await user.click(select);
    await user.click(await screen.findByRole('option', { name: 'Last 7 days' }));
    expect(onChange).toHaveBeenLastCalledWith({ time: '7d', from: '', to: '' });
    expect(screen.queryByLabelText('From')).toBeNull();
  });

  it.each(['a click', 'Enter'])('"Choose dates" once more keeps the dates, by %s', async (by) => {
    const { user, onChange } = renderTime(EXACT);
    const select = screen.getByRole('combobox', { name: 'Time' });
    if (by === 'Enter') act(() => select.focus());
    await (by === 'Enter' ? user.keyboard('{Enter}') : user.click(select));
    const option = await screen.findByRole('option', { name: 'Choose dates', selected: true });
    await waitFor(() => expect(document.activeElement).toBe(option));
    await (by === 'Enter' ? user.keyboard('{Enter}') : user.click(option));
    await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
    expect(onChange).not.toHaveBeenCalled();
    expect([field('From').value, field('To').value]).toEqual([
      '2026-12-01T09:00',
      '2026-12-02T18:00',
    ]);
  });

  it('takes a date when the field is left, not while it is typed', () => {
    const { onChange } = renderTime(DATES);
    type('From', '0002-12-01T09:00');
    type('From', '2026-12-01T09:00');
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.blur(field('From'));
    expect(onChange.mock.calls).toEqual([
      [{ time: 'dates', from: '2026-12-01T09:00:00.000Z', to: '' }],
    ]);
  });

  it('takes a date on Enter, with the whole last minute, and only once', () => {
    const { onChange } = renderTime(DATES);
    type('To', '2026-12-02T18:00');
    fireEvent.keyDown(field('To'), { key: 'Enter' });
    fireEvent.blur(field('To'));
    expect(onChange.mock.calls).toEqual([
      [{ time: 'dates', from: '', to: '2026-12-02T18:00:59.999Z' }],
    ]);
  });

  it('leaves the exact instant of a date nobody touched', () => {
    const { onChange } = renderTime(EXACT);
    expect(field('From').value).toBe('2026-12-01T09:00');
    fireEvent.blur(field('From'));
    expect(onChange).not.toHaveBeenCalled();
    type('To', '2026-12-03T18:00');
    fireEvent.blur(field('To'));
    expect(onChange).toHaveBeenLastCalledWith({ ...EXACT, to: '2026-12-03T18:00:59.999Z' });
  });

  it('an emptied field is no bound', () => {
    const { onChange } = renderTime(EXACT);
    type('From', '');
    fireEvent.blur(field('From'));
    expect(onChange).toHaveBeenLastCalledWith({ ...EXACT, from: '' });
  });

  it('refuses an end before the start until it is right', () => {
    const { onChange } = renderTime(EXACT);
    type('To', '2026-11-30T18:00');
    expect(field('To').getAttribute('aria-invalid')).toBeNull();
    fireEvent.blur(field('To'));
    const error = screen.getByText('Must not be before From');
    expect(field('To').getAttribute('aria-invalid')).toBe('true');
    expect(field('To').getAttribute('aria-describedby')).toBe(error.id);
    expect(onChange).not.toHaveBeenCalled();

    // The other field may be the wrong one.
    type('From', '2026-11-30T09:00');
    fireEvent.blur(field('From'));
    expect(screen.queryByText('Must not be before From')).toBeNull();
    expect(field('To').getAttribute('aria-invalid')).toBeNull();
    expect(onChange.mock.calls).toEqual([
      [{ time: 'dates', from: '2026-11-30T09:00:00.000Z', to: '2026-11-30T18:00:59.999Z' }],
    ]);
  });

  it('the same minute in both fields is a range', () => {
    const { onChange } = renderTime({ ...DATES, from: '2026-12-01T09:00:00.000Z' });
    type('To', '2026-12-01T09:00');
    fireEvent.blur(field('To'));
    expect(onChange).toHaveBeenCalledOnce();
  });

  it('a half-typed date changes nothing, and the field goes back to the date in use', () => {
    const { onChange } = renderTime(EXACT);
    // A browser gives an empty value for it, with this flag, which jsdom never sets.
    Object.defineProperty(field('From'), 'validity', { value: { badInput: true } });
    type('From', '');
    fireEvent.keyDown(field('From'), { key: 'Enter' });
    expect(field('From').value).toBe('');
    fireEvent.blur(field('From'));
    expect(field('From').value).toBe('2026-12-01T09:00');
    expect(onChange).not.toHaveBeenCalled();
  });

  it.each(['20266-12-01T09:00', '999999-12-01T09:00'])(
    'a year of too many digits (%s) is not a date, as a half-typed one',
    (value) => {
      const { onChange } = renderTime(EXACT);
      type('From', value);
      fireEvent.keyDown(field('From'), { key: 'Enter' });
      expect(field('From').value).toBe(value);
      fireEvent.blur(field('From'));
      expect(field('From').value).toBe('2026-12-01T09:00');
      expect(onChange).not.toHaveBeenCalled();
    },
  );

  it('follows the address, but keeps what is being typed in the other field', () => {
    const { go } = renderTime(EXACT);
    type('To', '2026-12-03T18:00');
    go({ ...EXACT, from: '2026-11-20T08:00:00.000Z' });
    expect(field('From').value).toBe('2026-11-20T08:00');
    expect(field('To').value).toBe('2026-12-03T18:00');
  });

  it('Clear takes the dates away', async () => {
    const { user } = renderTime(EXACT);
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(screen.queryByLabelText('From')).toBeNull();
    expect(screen.getByText('Any time')).toBeTruthy();
  });

  it('the error has its room before it comes, so nothing moves under the pointer', () => {
    renderTime(EXACT);
    const parts = () => Array.from(field('To').parentElement!.children, (part) => part.tagName);
    const before = parts();
    type('To', '2026-11-30T18:00');
    fireEvent.blur(field('To'));
    expect(screen.getByText('Must not be before From')).toBeTruthy();
    expect(parts()).toEqual(before);
  });

  it('Clear also takes away a date that is only typed', async () => {
    const { user } = renderTime(EXACT);
    await user.click(field('To'));
    type('To', '2026-12-03T18:00');
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(screen.queryByLabelText('To')).toBeNull();
    expect(screen.getByText('Any time')).toBeTruthy();
  });
});
