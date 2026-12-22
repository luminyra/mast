import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { cn } from "cn";

// What a stub's color says, each dark enough for white on it.
const inks = { blue: "bg-[#2558e8]", green: "bg-[#0e7a72]", amber: "bg-[#c2470f]", red: "bg-[#c0262d]", slate: "bg-[#5a6785]" } as const;

// Pass is one thing to know at a glance: its figure on the stub, what it
// means beside it, and the page that has more.
export function Pass({ to, stub, ink, title, note, sub }: { to: string; stub: ReactNode; ink: keyof typeof inks; title: string; note: string; sub?: ReactNode }) {
  return (
    <li className="min-w-0">
      <Link to={to as "/"} className="pass group grid h-full min-h-28 grid-cols-[var(--stub)_1fr] overflow-hidden rounded-2xl bg-muted ring-ring outline-none ring-inset [--notch:7px] [--stub:5rem] focus-visible:ring-2">
        <span className={cn("grid place-items-center border-r-2 border-dashed border-card text-xl font-semibold text-white tabular-nums", inks[ink])}>{stub}</span>
        <span className="flex min-w-0 flex-col justify-center gap-1 px-5 py-4">
          <span className="truncate text-section transition-colors group-hover:text-brand-ink">{title}</span>
          <span className="line-clamp-2 text-sm text-muted-foreground">{note}</span>
          {sub && <span className="text-sm text-muted-foreground">{sub}</span>}
        </span>
      </Link>
    </li>
  );
}
