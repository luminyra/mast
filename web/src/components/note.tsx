import { Info, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

// Note is something to know before going on: what a page cannot say, or,
// as a warning, what may go wrong.
export function Note({ children, tone = "info", action, className }: { children: ReactNode; tone?: "info" | "warning"; action?: ReactNode; className?: string }) {
  const Icon = tone === "warning" ? TriangleAlert : Info;
  return (
    <div role={tone === "warning" ? "alert" : "note"} className={cn("flex flex-wrap items-center gap-x-4 gap-y-3 rounded-2xl px-5 py-4 text-sm", tone === "warning" ? "bg-waiting-wash" : "bg-brand-wash", className)}>
      <Icon className={cn("size-4.5 shrink-0 self-start mt-0.5", tone === "warning" ? "text-warning" : "text-brand-ink")} aria-hidden="true" />
      <div className="min-w-0 flex-1 basis-56 text-pretty">{children}</div>
      {action}
    </div>
  );
}
