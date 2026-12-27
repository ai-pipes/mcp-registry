import { useId, useState, type SyntheticEvent } from 'react';
import { FilterSelect } from '@/components/FilterSelect.tsx';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { strings } from '@/strings.ts';
import {
  endsBeforeStart,
  fromLocalInput,
  toLocalInput,
  toLogTime,
  type LogTime,
  type TimeChoice,
} from './logTime.ts';

const t = strings.log;

const TIMES: { value: LogTime; label: string }[] = [
  { value: '24h', label: t.last24Hours },
  { value: '7d', label: t.last7Days },
  { value: 'dates', label: t.chooseDates },
];

const BOUNDS = ['from', 'to'] as const;
type Bound = (typeof BOUNDS)[number];

interface TimeFilterProps {
  value: TimeChoice;
  /** Never gets an end before the start. */
  onChange: (choice: TimeChoice) => void;
}

/** The two dates. One is taken when its field is left or on Enter: a date is typed in parts. */
function Dates({ value, onChange }: TimeFilterProps) {
  const id = useId();
  const [taken, setTaken] = useState(value);
  const [drafts, setDrafts] = useState({
    from: toLocalInput(value.from),
    to: toLocalInput(value.to),
  });
  const [refused, setRefused] = useState(false);
  // The address has changed (Back, a link, our own change). What is typed in the other field stays.
  if (value.from !== taken.from || value.to !== taken.to) {
    setTaken(value);
    setDrafts({
      from: value.from === taken.from ? drafts.from : toLocalInput(value.from),
      to: value.to === taken.to ? drafts.to : toLocalInput(value.to),
    });
  }

  // A date nobody touched stays the exact instant it was: the field shows only its minute.
  const read = (bound: Bound) =>
    drafts[bound] === toLocalInput(value[bound])
      ? value[bound]
      : fromLocalInput(drafts[bound], bound);
  // Typed only in part (such a field says it is empty), or with a year the server does not take.
  const isDate = (bound: Bound, field: HTMLInputElement) =>
    !field.validity.badInput && (drafts[bound] === '' || read(bound) !== '');
  const next: TimeChoice = { time: 'dates', from: read('from'), to: read('to') };
  const wrong = endsBeforeStart(next.from, next.to);

  function take() {
    setRefused(wrong);
    if (!wrong && (next.from !== value.from || next.to !== value.to)) onChange(next);
  }

  function leave(bound: Bound, { currentTarget: field }: SyntheticEvent<HTMLInputElement>) {
    if (isDate(bound, field)) {
      take();
      return;
    }
    // Back to the date that is in use; React would not touch a field whose value seems to be the same.
    const date = toLocalInput(value[bound]);
    field.value = date;
    setDrafts({ ...drafts, [bound]: date });
  }

  return BOUNDS.map((bound) => {
    const invalid = bound === 'to' && refused && wrong;
    return (
      <div key={bound} className="grid grid-cols-[auto_auto] items-center gap-x-2.5 gap-y-1">
        <Label htmlFor={`${id}-${bound}`} className="font-normal">
          {t[bound]}
        </Label>
        <Input
          id={`${id}-${bound}`}
          type="datetime-local"
          // Without a limit a browser takes years of six digits.
          max="9999-12-31T23:59"
          className="w-auto"
          value={drafts[bound]}
          onChange={(e) => setDrafts({ ...drafts, [bound]: e.target.value })}
          onBlur={(e) => leave(bound, e)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && isDate(bound, e.currentTarget)) take();
          }}
          {...(invalid && { 'aria-invalid': true, 'aria-describedby': `${id}-error` })}
        />
        {bound === 'to' && (
          // Its room is there before it: it comes when the field is left, so on a press, and would
          // move what is pressed from under the pointer.
          <p id={`${id}-error`} className="col-start-2 min-h-5 text-sm text-destructive">
            {invalid && t.toBeforeFrom}
          </p>
        )}
      </div>
    );
  });
}

/** The filter of a log by time, for the slot of `ListFilters`. */
export function TimeFilter({ value, onChange }: TimeFilterProps) {
  return (
    <>
      <FilterSelect
        label={t.time}
        any={t.anyTime}
        value={value.time}
        options={TIMES}
        onChange={(time) => onChange({ time: toLogTime(time), from: '', to: '' })}
      />
      {value.time === 'dates' && <Dates value={value} onChange={onChange} />}
    </>
  );
}
