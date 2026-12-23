// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The enterprise UI's texts. They live here, not in src/strings.ts, so the core build holds none of them.
export const licenseStrings = {
  title: 'Licence',
  coreOnly: 'Core features only',
  valid: (customer: string | null) => `Enterprise licence${customer ? `: ${customer}` : ''}`,
  trial: 'Trial',
  grace: (until: string) => `Licence expired, grace period until ${until}`,
  renewBefore: (day: string) => `Ends on ${day}: renew it`,
  trialEnds: (day: string) => `Trial ends on ${day}`,
  graceAudit: 'Audit records stop being sent after that',
  lapsed: 'Licence expired: renew it',
  lapsedAudit: 'Audit records are kept and sent after the renewal',
} as const;
