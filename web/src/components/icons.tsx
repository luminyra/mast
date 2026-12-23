import { type EntityKind, EntityIcon } from "@luminyra/console/entity-icon";
import { FileDiff, FileX2, FlaskConical, History, type LucideIcon, OctagonX, Pause, Play, Rocket, RotateCcw, Trophy } from "lucide-react";
import type { ReactNode } from "react";

// What was done, by the action's name in the audit log.
const actions: Record<string, LucideIcon> = {
  "flag.draft.updated": FileDiff,
  "flag.draft.discarded": FileX2,
  "flag.release.published": Rocket,
  "flag.release.rollback": History,
  "flag.killed": OctagonX,
  "experiment.created": FlaskConical,
  "experiment.started": Play,
  "experiment.paused": Pause,
  "experiment.concluded": Trophy,
};

export function ActionIcon({ action, restored }: { action: string; restored?: boolean }) {
  const Icon = restored ? RotateCcw : actions[action];
  return <EntityIcon kind="template" mark={Icon && <Icon />} className="max-sm:hidden" />;
}

// Named is the first cell of a table: the icon of what the row is, and its
// name, with a line under it. A narrow row keeps the room for the name.
export function Named({ kind, mark, children }: { kind: EntityKind; mark?: ReactNode; children: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-3">
      <EntityIcon kind={kind} mark={mark} className="max-sm:hidden" />
      <span className="flex min-w-0 flex-col items-start">{children}</span>
    </span>
  );
}
