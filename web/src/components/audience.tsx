import { EntityIcon } from "@luminyra/console/entity-icon";
import type { TFunction } from "i18next";
import { AppWindow, Building2, KeyRound, type LucideIcon, MonitorSmartphone, ShieldCheck, Tag, User, Users, UsersRound } from "lucide-react";

import { type ListCondition, listConditions, type Rule } from "@/lib/doc";

const icons: Record<ListCondition | "version" | "attribute", LucideIcon> = { subjects: User, apps: AppWindow, orgs: Building2, roles: ShieldCheck, org_roles: ShieldCheck, platforms: MonitorSmartphone, auth_methods: KeyRound, version: Tag, attribute: Tag };

interface Ask {
  kind: keyof typeof icons;
  name: string;
  values: string[];
}

// asksOf lists what a rule asks of a caller, all of which must hold.
export function asksOf(rule: Rule | undefined, t: TFunction): Ask[] {
  if (!rule) return [];
  return [
    ...listConditions.flatMap((kind) => (rule[kind]?.length ? [{ kind, name: t(`flags.conditions.${kind}`), values: rule[kind] }] : [])),
    ...(rule.version ? [{ kind: "version" as const, name: t("flags.version"), values: [rule.version] }] : []),
    ...Object.entries(rule.attributes ?? {}).map(([name, values]) => ({ kind: "attribute" as const, name, values })),
  ];
}

// audienceText says in a line who a rule is for: its first condition, and how
// many more there are.
export function audienceText(rule: Rule | undefined, t: TFunction): string {
  const [first, ...more] = asksOf(rule, t);
  if (!first) return t("ways.everyone");
  const text = `${first.name} ${first.values.slice(0, 2).join(", ")}${first.values.length > 2 ? " …" : ""}`;
  return more.length ? t("ways.andMore", { first: text, count: more.length }) : text;
}

// AudienceIcon is the icon of a rule's first condition: people, by what they
// are told apart.
export function AudienceIcon({ rule, rest }: { rule?: Rule; rest?: boolean }) {
  const first = rule && (listConditions.find((c) => rule[c]?.length) ?? (rule.version ? "version" : Object.keys(rule.attributes ?? {}).length ? "attribute" : undefined));
  const Icon = rest ? UsersRound : first ? icons[first] : Users;
  return <EntityIcon kind="segment" mark={<Icon />} />;
}

// Asks lists all a rule asks, for where there is room.
export function Asks({ rule, t }: { rule?: Rule; t: TFunction }) {
  const asks = asksOf(rule, t);
  if (asks.length === 0) return <p className="text-sm text-muted-foreground">{t("ways.asksNothing")}</p>;
  return (
    <ul className="flex flex-col gap-1.5 text-sm">
      {asks.map((a) => (
        <li key={`${a.kind} ${a.name}`} className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
          <span className="text-muted-foreground">{a.name}</span>
          {a.values.map((v) => (
            <code key={v} className="rounded-md bg-muted px-1.5 py-0.5 text-xs break-all">
              {v}
            </code>
          ))}
        </li>
      ))}
    </ul>
  );
}
