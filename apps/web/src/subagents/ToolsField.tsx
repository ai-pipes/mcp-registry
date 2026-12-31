import { XIcon } from 'lucide-react';
import { useRef, useState, type SyntheticEvent } from 'react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { strings } from '@/strings.ts';
import { isToolName, splitCommaList } from './subagentMd.ts';

const t = strings.subagentEditor;

/** The built-in tools offered as checkboxes; any other tool is typed in. */
const COMMON_TOOLS = ['Read', 'Grep', 'Glob', 'Edit', 'Write', 'Bash', 'WebFetch', 'WebSearch'];

interface ToolsFieldProps {
  /** `null`: inherit all tools. */
  value: string[] | null;
  onChange: (tools: string[] | null) => void;
}

/** True when the tools cannot be published: not inherited and none selected. */
export const toolsMissing = (tools: string[] | null): boolean => tools?.length === 0;

/** "Inherit all tools", checkboxes of the common built-in tools, and any other tool typed in. */
export function ToolsField({ value, onChange }: ToolsFieldProps) {
  const [entry, setEntry] = useState('');
  const [entryError, setEntryError] = useState<string | null>(null);
  // The selection before "Inherit all tools" was switched on, back when it is switched off.
  const stashed = useRef<string[]>([]);
  const tools = value ?? [];
  const other = tools.filter((tool) => !COMMON_TOOLS.includes(tool));
  const shownError = entryError ?? (toolsMissing(value) ? t.toolsRequired : null);

  function toggle(tool: string, on: boolean) {
    onChange(on ? [...tools, tool] : tools.filter((x) => x !== tool));
  }

  /** Adds the typed tool, or several separated by commas as Claude Code writes them. */
  function addOther(e: SyntheticEvent) {
    e.preventDefault();
    const added = splitCommaList(entry);
    if (added.length === 0) return;
    if (!added.every(isToolName)) {
      setEntryError(t.toolInvalid);
      return;
    }
    if (new Set(added).size !== added.length || added.some((tool) => tools.includes(tool))) {
      setEntryError(t.toolDuplicate);
      return;
    }
    onChange([...tools, ...added]);
    setEntry('');
    setEntryError(null);
  }

  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-1 text-sm font-medium">{t.tools}</legend>
      <Label className="flex items-center gap-2">
        <Checkbox
          checked={value === null}
          onCheckedChange={(on) => {
            if (on) {
              stashed.current = tools;
              onChange(null);
            } else {
              onChange(stashed.current);
            }
          }}
        />
        {t.inheritTools}
      </Label>
      {value !== null && (
        <>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {COMMON_TOOLS.map((tool) => (
              <Label key={tool} className="flex items-center gap-2 font-mono text-sm">
                <Checkbox
                  checked={tools.includes(tool)}
                  onCheckedChange={(on) => toggle(tool, on)}
                />
                {tool}
              </Label>
            ))}
          </div>
          {other.length > 0 && (
            <ul className="flex flex-wrap gap-1">
              {other.map((tool) => (
                <li key={tool}>
                  <Badge variant="secondary" className="gap-1 font-mono">
                    {tool}
                    <button
                      type="button"
                      aria-label={t.removeTool(tool)}
                      onClick={() => toggle(tool, false)}
                    >
                      <XIcon aria-hidden className="size-3" />
                    </button>
                  </Badge>
                </li>
              ))}
            </ul>
          )}
          <div className="flex max-w-md flex-col gap-2">
            <Label htmlFor="subagent-other-tool">{t.otherTool}</Label>
            <div className="flex gap-2">
              <Input
                id="subagent-other-tool"
                value={entry}
                maxLength={200}
                spellCheck={false}
                autoComplete="off"
                aria-invalid={entryError !== null || undefined}
                aria-describedby={
                  entryError
                    ? 'subagent-tools-error subagent-other-tool-hint'
                    : 'subagent-other-tool-hint'
                }
                onChange={(e) => {
                  setEntry(e.target.value);
                  setEntryError(null);
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') addOther(e);
                }}
              />
              <Button type="button" variant="outline" onClick={addOther}>
                {t.addTool}
              </Button>
            </div>
            <p id="subagent-other-tool-hint" className="text-sm text-muted-foreground">
              {t.otherToolHint}
            </p>
          </div>
        </>
      )}
      {shownError && (
        <p id="subagent-tools-error" role="alert" className="text-sm text-destructive">
          {shownError}
        </p>
      )}
    </fieldset>
  );
}
