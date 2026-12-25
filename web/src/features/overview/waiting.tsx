import { moreLink, Todo } from "@luminyra/console/overview";
import { Link } from "@tanstack/react-router";
import { FileDiff, OctagonX, Server } from "lucide-react";
import { useTranslation } from "react-i18next";

import type { Instance, Scope } from "@/lib/api";
import { instanceState } from "@/lib/instances";
import type { Workspace } from "@/lib/queries";
import { scopePath } from "@/lib/scope";

// Standing is where an environment stands, as its overview and its card in a
// unified console tell it.
export interface Standing {
  changes: number;
  flags: number;
  killed: string[];
  // tally counts the instances by how they stand with the live release, and
  // late are the states among them that need a look.
  tally: { current: number; behind: number; failing: number };
  late: ("failing" | "behind")[];
  // lost is the version of a release that mast cannot read, and badDraft says
  // so of the draft. Above the overview a notice tells more of them.
  lost?: string;
  badDraft: boolean;
}

export function standing(w?: Workspace, instances: Instance[] = []): Standing {
  const flags = Object.entries(w?.live.flags ?? {});
  const tally = { current: 0, behind: 0, failing: 0 };
  if (w) for (const i of instances) tally[instanceState(i, w.active.version)]++;
  return {
    changes: Object.keys(w?.changes ?? {}).length,
    flags: flags.length,
    killed: flags.filter(([, f]) => f.killed).map(([k]) => k),
    tally,
    lost: w?.unreadable?.version,
    badDraft: !!w?.badDraft,
    late: (["failing", "behind"] as const).filter((s) => tally[s] > 0),
  };
}

// Where there is little room, more killed flags than this are one row.
const named = 2;

// waiting counts the rows of Waiting.
export const waiting = ({ late, killed, changes, lost, badDraft }: Standing, brief = false) => (brief ? Number(!!lost) + Number(badDraft) : 0) + late.length + (brief && killed.length > named ? 1 : killed.length) + Number(changes > 0);

// Waiting is what needs doing in an environment: Todos, for the overview, and
// brief for the card.
export function Waiting({ scope, standing: s, brief = false }: { scope: Scope; standing: Standing; brief?: boolean }) {
  const { t } = useTranslation();
  const to = (page: string) => scopePath(scope, page) as "/";
  return (
    <>
      {brief && s.lost && (
        <Todo tone="bad" title={t("overview.lost", { version: s.lost })} action={<Link to={to(`releases/${s.lost}`)} className={moreLink}>{t("overview.seeRelease")}</Link>}>
          {t("overview.lostHint")}
        </Todo>
      )}
      {brief && s.badDraft && (
        <Todo icon={<FileDiff />} title={t("overview.badDraft")} action={<Link to={to("draft")} className={moreLink}>{t("notices.toDraft")}</Link>}>
          {t("overview.badDraftHint")}
        </Todo>
      )}
      {s.late.map((state) => (
        <Todo key={state} icon={<Server />} tone={state === "failing" ? "bad" : "warn"} title={t(`overview.late.${state}`, { count: s.tally[state] })} action={<Link to={to("instances")} className={moreLink}>{t("overview.whichInstances")}</Link>}>
          {t(`overview.lateHint.${state}`)}
        </Todo>
      ))}
      {brief && s.killed.length > named ? (
        <Todo icon={<OctagonX />} tone="bad" title={t("overview.killedFlags", { count: s.killed.length })} action={<Link to={to("flags")} className={moreLink}>{t("overview.seeFlags")}</Link>}>
          {t("overview.killedHints")}
        </Todo>
      ) : (
        s.killed.map((k) => (
          <Todo key={k} icon={<OctagonX />} tone="bad" title={<span className="font-mono text-[13px]">{k}</span>} action={<Link to={to(`flags/${encodeURIComponent(k)}`)} className={moreLink}>{t("overview.openFlag")}</Link>}>
            {t("overview.killedHint")}
          </Todo>
        ))
      )}
      {s.changes > 0 && (
        <Todo icon={<FileDiff />} title={t("overview.draftChanges", { count: s.changes })} action={<Link to={to("draft")} className={moreLink}>{t("draft.review")}</Link>}>
          {t("overview.waiting")}
        </Todo>
      )}
    </>
  );
}
