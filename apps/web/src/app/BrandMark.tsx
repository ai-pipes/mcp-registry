/** The drawing of public/favicon.svg in the colours of the theme: its own one is too dark on a dark bar. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg aria-hidden viewBox="0 0 32 32" className={className}>
      <g className="fill-none stroke-brand-text" strokeLinecap="round" strokeWidth="4">
        <path d="M3 16 H11" />
        <path d="M11 16 C19 16 19 5 29 5" />
        <path d="M11 16 H29" />
        <path d="M11 16 C19 16 19 27 29 27" />
      </g>
      <circle cx="11" cy="16" r="5" className="fill-brand-text" />
      <circle cx="11" cy="16" r="2" className="fill-card" />
    </svg>
  );
}
