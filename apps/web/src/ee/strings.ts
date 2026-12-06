// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The enterprise UI's texts. They live here, not in src/strings.ts, so the core build holds none of them.
export const licenseStrings = {
  title: 'Licence',
  coreOnly: 'Core features only',
  valid: (customer: string | null) => `Enterprise licence${customer ? `: ${customer}` : ''}`,
  trial: 'Trial',
  grace: (until: string) => `Licence expired, grace period until ${until}`,
  seats: (used: number, seats: number) => `${used} of ${seats} seats`,
} as const;
