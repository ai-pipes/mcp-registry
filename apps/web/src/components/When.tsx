import { formatDateTime, formatShortDate, formatShortDateTime } from '@/lib/format.ts';

/** The day, or with `time` the minute; the title has it all. */
export function When({ iso, time = false }: { iso: string; time?: boolean }) {
  return (
    <time
      dateTime={iso}
      title={formatDateTime(iso)}
      className={time ? undefined : 'whitespace-nowrap'}
    >
      {time ? formatShortDateTime(iso) : formatShortDate(iso)}
    </time>
  );
}
