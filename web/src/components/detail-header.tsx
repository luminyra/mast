import { DetailHeader as Header } from "@luminyra/console/detail-header";
import type { ComponentProps } from "react";

import { EnvBadge } from "@/components/page-header";
import { useApps } from "@/lib/apps";
import { useScope } from "@/lib/scope";

export { DetailError, DetailHeaderSkeleton } from "@luminyra/console/detail-header";

// DetailHeader heads the page of one thing. Its environment is always there, as
// in a page's header.
export function DetailHeader({ mono, description, status, title, ...props }: Omit<ComponentProps<typeof Header>, "about" | "nameClassName"> & { mono?: boolean }) {
  const { app } = useScope();
  const { name } = useApps()(app);
  return <Header {...props} title={`${title ?? props.name} · ${name}`} nameClassName={mono ? "font-mono text-2xl" : undefined} status={<><EnvBadge />{status}</>} about={description} />;
}
