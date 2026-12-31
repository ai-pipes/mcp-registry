-- When a version was rejected: its author reads the note and the text again until something is
-- published after it. A version rejected without this column being written has no time and is not
-- shown again.
alter table artifacts.versions add column rejected_at timestamptz;
