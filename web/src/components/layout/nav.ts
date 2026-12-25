import { Activity, CircleX, FileDiff, FlaskConical, Flag, History, LayoutDashboard, LayoutGrid, type LucideIcon, Radio, ScrollText, Settings, Shapes, TestTubeDiagonal } from "lucide-react";

export interface NavItem {
  // page is the page's address within an app and environment.
  page: string;
  label: "overview" | "flags" | "draft" | "releases" | "evaluate" | "experiments" | "events" | "schemas" | "rejected" | "instances" | "audit" | "apps" | "settings";
  icon: LucideIcon;
  // wide marks the pages about the whole app, whatever the environment.
  wide?: boolean;
}

export interface NavGroup {
  title?: "flags" | "learn" | "operations";
  items: NavItem[];
}

// nav lists the console's pages; every role sees them all, and what a
// role cannot do is left off the pages themselves.
export const nav: NavGroup[] = [
  { items: [{ page: "", label: "overview", icon: LayoutDashboard }] },
  {
    title: "flags",
    items: [
      { page: "flags", label: "flags", icon: Flag },
      { page: "draft", label: "draft", icon: FileDiff },
      { page: "releases", label: "releases", icon: History },
      { page: "evaluate", label: "evaluate", icon: TestTubeDiagonal },
    ],
  },
  {
    title: "learn",
    items: [
      { page: "experiments", label: "experiments", icon: FlaskConical },
      { page: "events", label: "events", icon: Activity },
      { page: "schemas", label: "schemas", icon: Shapes, wide: true },
      { page: "rejected", label: "rejected", icon: CircleX, wide: true },
    ],
  },
  {
    title: "operations",
    items: [
      { page: "instances", label: "instances", icon: Radio },
      { page: "audit", label: "audit", icon: ScrollText, wide: true },
      { page: "apps", label: "apps", icon: LayoutGrid, wide: true },
      { page: "settings", label: "settings", icon: Settings, wide: true },
    ],
  },
];

// pageOf is the part of an address after its app and environment.
export const pageOf = (pathname: string) => pathname.split("/").slice(3).join("/");

// within says whether the open page is the one named, or under it.
export const within = (open: string, page: string) => open === page || (page !== "" && open.startsWith(`${page}/`));
