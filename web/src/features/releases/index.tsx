import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { Badge } from "@luminyra/console/ui/badge";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { History } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { LoadOlder } from "@/components/load-older";
import { Named } from "@/components/icons";
import { PageHeader } from "@/components/page-header";
import type { Release } from "@/lib/api";
import { type Change, changes, parseDoc } from "@/lib/doc";
import { shortSHA } from "@/lib/format";
import { releasePagesQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Releases lists what was published, newest first.
export function Releases() {
  const { t } = useTranslation();
  const scope = useScope();
  const list = useInfiniteQuery(releasePagesQuery(scope));
  const releases = list.data?.pages.flatMap((p) => p.items);
  const active = releases?.find((r) => !r.unreadable)?.version;
  // What each release changed against the one before it. The oldest that is
  // loaded has none to compare with, unless it is the first.
  const tallies = useMemo(() => {
    const docs = new Map(list.data?.pages.flatMap((p) => p.items).filter((r) => !r.unreadable).map((r) => [Number(r.version), parseDoc(r.documentJson)]));
    return new Map(
      [...docs].map(([v, doc]) => {
        const before = v === 1 ? { flags: {} } : docs.get(v - 1);
        return [String(v), before && Object.values(changes(before, doc))] as const;
      }),
    );
  }, [list.data]);
  const col = columns<Release>();
  const cols = col.columns([
    col.display({
      id: "version",
      header: t("releases.release"),
      cell: ({ row: { original: r } }) => (
        <Named kind="result" mark={<History />}>
        <span className="flex flex-wrap items-center gap-2">
          <Link to={scope.to(`releases/${r.version}`)} className="font-medium text-link tabular-nums">
            v{r.version}
          </Link>
          {r.unreadable && <Badge variant="destructive">{t("releases.unreadable")}</Badge>}
          {r.version === active && <Badge variant="success">{t("releases.active")}</Badge>}
        </span>
        </Named>
      ),
    }),
    col.accessor("comment", { header: t("releases.comment"), cell: ({ getValue }) => (getValue() ? <span className="line-clamp-2 break-words">{getValue()}</span> : <span className="text-muted-foreground">—</span>) }),
    col.display({ id: "changed", header: t("releases.changed"), cell: ({ row: { original: r } }) => <Tally changes={tallies.get(r.version)} /> }),
    col.accessor("publishedBy", { header: t("releases.by"), cell: ({ getValue }) => <Actor id={getValue()} /> }),
    col.display({ id: "at", header: t("releases.at"), cell: ({ row }) => <When value={row.original.publishedAt ?? undefined} /> }),
    col.accessor("sha256", { header: "SHA-256", meta: { className: "@max-[52rem]/table:hidden" }, cell: ({ getValue }) => <code className="font-mono text-xs text-muted-foreground">{shortSHA(getValue())}</code> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.releases")} description={t("releases.description")} />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(r) => r.version} data={releases} loading={list.isPending} error={list.error} search={releases?.length ? t("releases.search") : undefined} empty={t("releases.empty")} />
      </Card>
      <LoadOlder list={list} />
    </>
  );
}

const inks: Record<Change, string> = { added: "text-diff-add-ink", modified: "text-warning", removed: "text-diff-del-ink" };
const signs: Record<Change, string> = { added: "+", modified: "~", removed: "−" };

// Tally counts the flags a release added, modified and removed.
function Tally({ changes: all }: { changes?: Change[] }) {
  const { t } = useTranslation();
  if (!all) return <span className="text-muted-foreground">—</span>;
  if (all.length === 0) return <span className="text-muted-foreground">{t("releases.unchanged")}</span>;
  return (
    <span className="flex flex-wrap gap-x-3 text-xs tabular-nums">
      {(["added", "modified", "removed"] as const).map((c) => {
        const n = all.filter((x) => x === c).length;
        return (
          n > 0 && (
            <span key={c} className="whitespace-nowrap">
              <span className={`font-medium ${inks[c]}`}>
                {signs[c]}
                {n}
              </span>{" "}
              <span className="text-muted-foreground">{t(`changes.${c}`)}</span>
            </span>
          )
        );
      })}
    </span>
  );
}
