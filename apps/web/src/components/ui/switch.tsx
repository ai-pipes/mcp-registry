"use client"

import { Switch as SwitchPrimitive } from "@base-ui/react/switch"
import { cn } from "cn"

// changed: the look of the design: 38px by 22px, the brand colour when on; focus is in global.css
function Switch({ className, ...props }: SwitchPrimitive.Root.Props) {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      className={cn(
        "peer relative inline-flex h-[22px] w-[38px] shrink-0 items-center rounded-full border border-transparent p-0.5 align-middle transition-colors after:absolute after:-inset-x-3 after:-inset-y-2 aria-invalid:border-destructive data-checked:bg-brand data-disabled:cursor-not-allowed data-disabled:opacity-50 data-unchecked:bg-input",
        className
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="pointer-events-none block size-4 rounded-full bg-card transition-transform data-checked:translate-x-4 data-checked:bg-brand-foreground"
      />
    </SwitchPrimitive.Root>
  )
}

export { Switch }
