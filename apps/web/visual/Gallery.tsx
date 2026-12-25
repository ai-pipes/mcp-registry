import { PlusIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { Button } from '@/components/ui/button.tsx';

const VARIANTS = ['default', 'outline', 'secondary', 'ghost', 'destructive', 'link'] as const;
const SIZES = ['xs', 'sm', 'default', 'lg'] as const;
const ICON_SIZES = ['icon-xs', 'icon-sm', 'icon', 'icon-lg'] as const;

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3">
      <h2 className="text-lg font-semibold">{title}</h2>
      <div className="flex flex-wrap items-center gap-3">{children}</div>
    </section>
  );
}

/**
 * Every UI kit component in its states, for the screenshots. `data-visual-gallery` is the marker
 * scripts/check-edition-dist.mjs refuses in a product build.
 */
export function Gallery() {
  return (
    <div data-visual-gallery className="space-y-8">
      <Section title="Button variants">
        {VARIANTS.map((variant) => (
          <Button key={variant} variant={variant}>
            {variant}
          </Button>
        ))}
      </Section>
      <Section title="Button variants, disabled">
        {VARIANTS.map((variant) => (
          <Button key={variant} variant={variant} disabled>
            {variant}
          </Button>
        ))}
      </Section>
      <Section title="Button sizes">
        {SIZES.map((size) => (
          <Button key={size} size={size}>
            <PlusIcon data-icon="inline-start" />
            {size}
          </Button>
        ))}
        {ICON_SIZES.map((size) => (
          <Button key={size} size={size} variant="outline" aria-label={size}>
            <PlusIcon />
          </Button>
        ))}
      </Section>
    </div>
  );
}
