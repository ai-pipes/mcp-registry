// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// JSON that keeps integers past 2^53 exact: ids in tool answers must reach the script unchanged,
// and steps must leave the runner with the digits the script made.

// A JSON integer literal: digits, an optional minus sign, no fraction or exponent.
const integerLiteral = /^-?\d+$/;

// The reviver of JSON.parse with the source text of each primitive (Node 21 and later; the
// TypeScript lib in use lacks the third argument).
type Reviver = (key: string, value: unknown, context?: { source?: string }) => unknown;

function exactly(wrap: (digits: string) => unknown): Reviver {
  return (_key, value, context) =>
    typeof value === 'number' &&
    !Number.isSafeInteger(value) &&
    context?.source !== undefined &&
    integerLiteral.test(context.source)
      ? wrap(context.source)
      : value;
}

const toBigInt = exactly((digits) => BigInt(digits));
const toRaw = exactly((digits) => JSON.rawJSON(digits));

// parseWithBigInts parses JSON text with every integer past 2^53 as a BigInt.
export function parseWithBigInts(text: string): object {
  const value: unknown = JSON.parse(text, toBigInt);
  if (typeof value !== 'object' || value === null) {
    throw new TypeError('expected a JSON object');
  }
  return value;
}

// parseWithRawIntegers parses JSON text with every integer past 2^53 as raw JSON, which
// JSON.stringify writes back unchanged.
export function parseWithRawIntegers(text: string): unknown {
  return JSON.parse(text, toRaw);
}
