import { cn } from "cn";

// Logo is mast's mark: signal flags on a mast. It stands in until the
// project has artwork of its own, as the other services do.
export function Logo({ className }: { className?: string }) {
  return <img src={`${import.meta.env.BASE_URL}logo.svg`} alt="" width={64} height={64} className={cn("rounded-[22%] shadow-xs ring-1 ring-foreground/10", className)} />;
}
