import { IdTicket as Ticket } from "@luminyra/console/id-ticket";
import type { ComponentProps } from "react";

import { EnvBadge } from "@/components/page-header";
import { useScope } from "@/lib/scope";

export { IdTicketSkeleton } from "@luminyra/console/id-ticket";

// IdTicket heads the page of one thing. Its environment is always there, as
// in a page's header.
export function IdTicket({ mono, description, status, title, ...props }: Omit<ComponentProps<typeof Ticket>, "about" | "nameClassName"> & { mono?: boolean }) {
  const { app } = useScope();
  return <Ticket {...props} title={`${title ?? props.name} · ${app}`} nameClassName={mono ? "font-mono text-2xl" : undefined} status={<><EnvBadge />{status}</>} about={description} />;
}
