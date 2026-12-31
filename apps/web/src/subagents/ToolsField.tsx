import { XIcon } from 'lucide-react';
import type { RefObject, SyntheticEvent } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { RadioChoice } from '@/components/RadioChoice.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { RadioGroup } from '@/components/ui/radio-group';
import { strings } from '@/strings.ts';
import { isToolName, splitCommaList } from './subagentMd.ts';

const t = strings.subagentEditor;

/** The built-in tools offered as checkboxes; any other tool is typed in. */
const COMMON_TOOLS = ['Read', 'Grep', 'Glob', 'Edit', 'Write', 'Bash', 'WebFetch', 'WebSearch'];

/** What is typed as another tool and not added yet, and why it is refused. */
export interface TypedTool {
  text: string;
  error: string | null;
}

interface ToolsFieldProps {
  /** `null`: all tools. */
  value: string[] | null;
  /** The tools chosen before "All tools" was: back when that is no longer so. */
  before: string[];
  onChange: (tools: string[] | null) => void;
  typed: TypedTool;
  onType: (typed: TypedTool) => void;
  /** The field of another tool: takes the focus of a tool that is removed. */
  input: RefObject<HTMLInputElement | null>;
  /** Nothing can be edited. */
  locked: boolean;
}

/** True when the tools cannot be published: only the chosen ones, and none is. */
export const toolsMissing = (tools: string[] | null): boolean => tools?.length === 0;

/** All tools, or the chosen ones: checkboxes of the common ones, and any other one typed in. */
export function ToolsField({
  value,
  before,
  onChange,
  typed,
  onType,
  input,
  locked,
}: ToolsFieldProps) {
  const tools = value ?? [];
  const other = tools.filter((tool) => !COMMON_TOOLS.includes(tool));
  const errors = [
    { id: 'subagent-other-tool-error', text: typed.error },
    { id: 'subagent-tools-error', text: toolsMissing(value) ? t.toolsRequired : null },
  ].filter((error) => error.text !== null);

  function toggle(tool: string, on: boolean) {
    onChange(on ? [...tools, tool] : tools.filter((x) => x !== tool));
  }

  /** Adds the typed tool, or several separated by commas as Claude Code writes them. */
  function addOther(e: SyntheticEvent) {
    e.preventDefault();
    if (locked) return;
    const refuse = (why: string) => onType({ ...typed, error: why });
    const added = splitCommaList(typed.text);
    if (added.length === 0) return;
    if (!added.every(isToolName)) return refuse(t.toolInvalid);
    if (new Set(added).size !== added.length) return refuse(t.toolTwice);
    if (added.some((tool) => tools.includes(tool))) return refuse(t.toolDuplicate);
    onChange([...tools, ...added]);
    onType({ text: '', error: null });
  }

  return (
    <fieldset className="flex min-w-0 flex-col gap-3">
      <legend className="mb-2.5 text-[0.9375rem] leading-none font-medium">{t.tools}</legend>
      <RadioGroup
        aria-label={t.tools}
        value={value === null ? 'all' : 'chosen'}
        readOnly={locked}
        onValueChange={(v) => onChange(v === 'all' ? null : before)}
      >
        <RadioChoice value="all" label={t.allTools} hint={t.allToolsHint} />
        <RadioChoice value="chosen" label={t.chosenTools} />
      </RadioGroup>
      {value !== null && (
        <div className="flex flex-col gap-3 pl-[25px]">
          <div className="flex flex-wrap gap-x-5 gap-y-2.5">
            {COMMON_TOOLS.map((tool) => (
              <Label key={tool} className="font-mono text-[0.8125rem] font-normal">
                <Checkbox
                  checked={tools.includes(tool)}
                  readOnly={locked}
                  onCheckedChange={(on) => toggle(tool, on)}
                />
                {tool}
              </Label>
            ))}
          </div>
          {other.length > 0 && (
            <ul className="flex flex-wrap gap-1.5">
              {other.map((tool) => (
                <li key={tool} className="min-w-0">
                  <Badge
                    variant="secondary"
                    className="h-auto min-h-6 max-w-full pr-0 font-mono wrap-anywhere whitespace-normal"
                  >
                    {tool}
                    <HandOverButton
                      heir={input}
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t.removeTool(tool)}
                      disabled={locked}
                      focusableWhenDisabled
                      onClick={() => toggle(tool, false)}
                    >
                      <XIcon aria-hidden />
                    </HandOverButton>
                  </Badge>
                </li>
              ))}
            </ul>
          )}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="subagent-other-tool">{t.otherTool}</Label>
            <div className="flex gap-2.5">
              <Input
                ref={input}
                id="subagent-other-tool"
                value={typed.text}
                readOnly={locked}
                spellCheck={false}
                autoComplete="off"
                placeholder={t.otherToolPlaceholder}
                aria-invalid={typed.error !== null || undefined}
                aria-describedby={[...errors.map((e) => e.id), 'subagent-other-tool-hint'].join(
                  ' ',
                )}
                onChange={(e) => onType({ text: e.target.value, error: null })}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') addOther(e);
                }}
              />
              <Button
                type="button"
                variant="outline"
                disabled={locked}
                focusableWhenDisabled
                onClick={addOther}
              >
                {t.addTool}
              </Button>
            </div>
            <p id="subagent-other-tool-hint" className="text-sm text-muted-foreground">
              {t.otherToolHint}
            </p>
            {errors.map((e) => (
              <p key={e.id} id={e.id} role="alert" className="text-sm text-destructive">
                {e.text}
              </p>
            ))}
          </div>
        </div>
      )}
    </fieldset>
  );
}
