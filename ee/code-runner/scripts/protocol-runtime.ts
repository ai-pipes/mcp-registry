// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The checks behind the parsers of src/protocol.ts. scripts/protocol-gen.ts copies what lies
// between the two markers into it as blocks separated by a blank line, each only when the
// generated code uses its name. A module of its own, so that lint, the type checker and the
// formatter see the code as they see protocol.ts; test/protocol.test.ts tests it.

// protocol-gen: runtime begins
// ProtocolIssue says where a message breaks the protocol schema and what was expected there. It
// never holds the value: messages carry code, arguments and results.
export interface ProtocolIssue {
  issue: string;
}

type Issue = string | undefined;

type Check = (x: unknown, at: string) => Issue;

interface Optional {
  optional: Check;
}

function isRecord(x: unknown): x is Record<string, unknown> {
  return typeof x === 'object' && x !== null && !Array.isArray(x);
}

// pointer appends a property name or an index to a JSON Pointer (RFC 6901).
function pointer(at: string, name: string | number): string {
  return `${at}/${String(name).replaceAll('~', '~0').replaceAll('/', '~1')}`;
}

function expected(at: string, what: string): string {
  return `${at === '' ? '(root)' : at}: expected ${what}`;
}

// codePoints counts the characters of s as JSON Schema does, stopping past limit.
function codePoints(s: string, limit: number): number {
  let n = 0;
  for (let i = 0; i < s.length && n <= limit; n++) {
    i += (s.codePointAt(i) ?? 0) > 0xffff ? 2 : 1;
  }
  return n;
}

// isJSON reports whether x is a JSON value as JSON.parse returns it: a tree of null, booleans,
// finite numbers, strings, arrays and plain objects.
function isJSON(x: unknown): boolean {
  const seen = new Set<object>();
  const stack: unknown[] = [x];
  while (stack.length > 0) {
    const v = stack.pop();
    if (v === null || typeof v === 'boolean' || typeof v === 'string') {
      continue;
    }
    if (typeof v === 'number') {
      if (!Number.isFinite(v)) {
        return false;
      }
      continue;
    }
    if (typeof v !== 'object' || seen.has(v)) {
      return false;
    }
    seen.add(v);
    if (Array.isArray(v)) {
      for (const e of v as unknown[]) {
        stack.push(e);
      }
      continue;
    }
    const proto: unknown = Object.getPrototypeOf(v);
    if (proto !== Object.prototype && proto !== null) {
      return false;
    }
    for (const e of Object.values(v)) {
      stack.push(e);
    }
  }
  return true;
}

const anyJSON: Check = (x, at) => (isJSON(x) ? undefined : expected(at, 'a JSON value'));

const aBoolean: Check = (x, at) => (typeof x === 'boolean' ? undefined : expected(at, 'a boolean'));

function literal(...values: (string | number | boolean)[]): Check {
  const all = values.map((v) => JSON.stringify(v)).join(', ');
  const what = values.length === 1 ? all : `one of ${all}`;
  return (x, at) => (values.some((v) => v === x) ? undefined : expected(at, what));
}

function aString(o: { maxLength?: number; pattern?: string } = {}): Check {
  const re = o.pattern === undefined ? undefined : new RegExp(o.pattern, 'u');
  let what = 'a string';
  if (o.maxLength !== undefined) {
    what += ` of at most ${o.maxLength} characters`;
  }
  if (o.pattern !== undefined) {
    what += ` matching ${o.pattern}`;
  }
  return (x, at) => {
    if (typeof x !== 'string') {
      return expected(at, what);
    }
    const max = o.maxLength;
    if (max !== undefined && x.length > max && codePoints(x, max) > max) {
      return expected(at, what);
    }
    return re === undefined || re.test(x) ? undefined : expected(at, what);
  };
}

function anInteger(o: { minimum?: number; maximum?: number } = {}): Check {
  const { minimum: min, maximum: max } = o;
  let what = 'an integer';
  if (min !== undefined && max !== undefined) {
    what += ` from ${min} to ${max}`;
  } else if (min !== undefined) {
    what += ` >= ${min}`;
  } else if (max !== undefined) {
    what += ` <= ${max}`;
  }
  return (x, at) =>
    typeof x === 'number' &&
    Number.isSafeInteger(x) &&
    (min === undefined || x >= min) &&
    (max === undefined || x <= max)
      ? undefined
      : expected(at, what);
}

function anArray(items: Check, o: { maxItems?: number } = {}): Check {
  const what = o.maxItems === undefined ? 'an array' : `an array of at most ${o.maxItems} items`;
  return (x, at) => {
    if (!Array.isArray(x) || (o.maxItems !== undefined && x.length > o.maxItems)) {
      return expected(at, what);
    }
    const list: unknown[] = x;
    for (const [i, v] of list.entries()) {
      const issue = items(v, pointer(at, i));
      if (issue !== undefined) {
        return issue;
      }
    }
    return undefined;
  };
}

function aRecord(values: Check): Check {
  return (x, at) => {
    if (!isRecord(x)) {
      return expected(at, 'an object');
    }
    for (const [k, v] of Object.entries(x)) {
      const issue = values(v, pointer(at, k));
      if (issue !== undefined) {
        return issue;
      }
    }
    return undefined;
  };
}

function notRequired(check: Check): Optional {
  return { optional: check };
}

function anObject(props: Readonly<Record<string, Check | Optional>>): Check {
  return (x, at) => {
    if (!isRecord(x)) {
      return expected(at, 'an object');
    }
    for (const [name, prop] of Object.entries(props)) {
      const here = pointer(at, name);
      if (!Object.hasOwn(x, name)) {
        if (typeof prop === 'function') {
          return `${here}: missing`;
        }
        continue;
      }
      const issue = (typeof prop === 'function' ? prop : prop.optional)(x[name], here);
      if (issue !== undefined) {
        return issue;
      }
    }
    for (const name of Object.keys(x)) {
      if (!Object.hasOwn(props, name)) {
        return `${pointer(at, name)}: not allowed`;
      }
    }
    return undefined;
  };
}

// union picks the variant by the value of tag; the variant checks the tag's type itself.
function union(tag: string, variants: Readonly<Record<string, Check>>): Check {
  const what = `one of ${Object.keys(variants).join(', ')}`;
  return (x, at) => {
    if (!isRecord(x)) {
      return expected(at, 'an object');
    }
    const v = x[tag];
    const key = typeof v === 'string' || typeof v === 'boolean' ? String(v) : undefined;
    const check = key !== undefined && Object.hasOwn(variants, key) ? variants[key] : undefined;
    return check === undefined ? expected(pointer(at, tag), what) : check(x, at);
  };
}
// protocol-gen: runtime ends

export type { Check, Optional };
export {
  aBoolean,
  aRecord,
  aString,
  anArray,
  anInteger,
  anObject,
  anyJSON,
  isJSON,
  literal,
  notRequired,
  union,
};
