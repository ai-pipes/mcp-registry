import * as React from "react"
import { Input as InputPrimitive } from "@base-ui/react/input"
import { cn } from "cn"

// changed: the look of the design: 42px, `sm` 38px, on a phone always 44px and 16px text; focus is in
// global.css. --control-height as in button.tsx. `size` replaces the HTML attribute, which nothing uses
function Input({
  className,
  type,
  size = "default",
  ...props
}: Omit<React.ComponentProps<"input">, "size"> & { size?: "sm" | "default" }) {
  return (
    <InputPrimitive
      type={type}
      data-slot="input"
      data-size={size}
      className={cn(
        "h-(--control-height) [--control-height:--spacing(11)] md:[--control-height:--spacing(10.5)] md:data-[size=sm]:[--control-height:--spacing(9.5)] w-full min-w-0 rounded-md border border-input bg-card px-3 py-1 text-base transition-colors file:inline-flex file:h-7 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground placeholder:text-muted-foreground disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive md:text-[0.9375rem]",
        className
      )}
      {...props}
    />
  )
}

export { Input }
