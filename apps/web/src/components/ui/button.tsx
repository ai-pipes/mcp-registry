import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

// changed: the look of the design: round, 40px (sm 34px, on a phone 44px and 38px); focus is in global.css.
// The phone changes --control-height, not the height class, so a caller's own h-* or size-* always wins.
// data-disabled: with focusableWhenDisabled the button is off without the `disabled` attribute.
// The border colour is in the variants: a link styled with buttonVariants() has no cn() to merge it
const buttonVariants = cva(
  "group/button inline-flex shrink-0 items-center justify-center rounded-4xl border text-[0.9375rem] font-medium tracking-[-0.01em] whitespace-nowrap transition-[color,background-color,border-color,opacity,translate] select-none active:not-aria-[haspopup]:translate-y-px disabled:pointer-events-none disabled:opacity-55 data-disabled:pointer-events-none data-disabled:opacity-55 aria-invalid:border-destructive [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4.5",
  {
    variants: {
      variant: {
        default: "border-transparent bg-primary text-primary-foreground hover:bg-primary/85",
        outline:
          "border-border bg-card hover:border-input aria-expanded:border-input",
        secondary:
          "border-transparent bg-secondary text-secondary-foreground hover:bg-[color-mix(in_oklch,var(--secondary),var(--foreground)_5%)] aria-expanded:bg-secondary aria-expanded:text-secondary-foreground",
        ghost:
          "border-transparent hover:bg-muted hover:text-foreground aria-expanded:bg-muted aria-expanded:text-foreground",
        destructive:
          "border-transparent bg-destructive-muted text-destructive hover:border-destructive",
        link: "border-transparent text-brand-text underline-offset-4 hover:underline",
      },
      size: {
        default: "h-(--control-height) gap-[7px] px-4.5 [--control-height:--spacing(11)] md:[--control-height:--spacing(10)]",
        xs: "h-6 gap-1 px-2 text-xs [&_svg:not([class*='size-'])]:size-3",
        sm: "h-(--control-height) gap-[7px] px-3.5 [--control-height:--spacing(9.5)] md:[--control-height:--spacing(8.5)]",
        lg: "h-11 gap-[7px] px-5",
        icon: "size-(--control-height) [--control-height:--spacing(11)] md:[--control-height:--spacing(10)]",
        "icon-xs": "size-6 [&_svg:not([class*='size-'])]:size-3",
        "icon-sm": "size-(--control-height) [--control-height:--spacing(9.5)] md:[--control-height:--spacing(8.5)]",
        "icon-lg": "size-11",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)

function Button({
  className,
  variant = "default",
  size = "default",
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof buttonVariants>) {
  return (
    <ButtonPrimitive
      data-slot="button"
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
