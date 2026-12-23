import { CopyButton } from "@luminyra/console/copy-button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@luminyra/console/ui/dialog";
import { type ReactNode, useState } from "react";

import { CodeBlock } from "@/components/diff-view";

// JSONDialog shows a record's JSON, with what else is known above it. It
// keeps its last record while it closes, so that it does not go blank.
export function JSONDialog({ title, description, json, open, onClose, children }: { title: string; description?: string; json?: string; open: boolean; onClose: () => void; children?: ReactNode }) {
  const [last, setLast] = useState({ title, description, json, children });
  if (open && (last.title !== title || last.json !== json || last.description !== description)) setLast({ title, description, json, children });
  const now = open ? { title, description, json, children } : last;
  let text = now.json ?? "";
  try {
    text = JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    // What is not JSON shows as it is.
  }
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="max-h-[85svh] grid-rows-[auto_minmax(0,1fr)] sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="font-mono break-all">{now.title}</DialogTitle>
          {now.description && <DialogDescription className="break-words">{now.description}</DialogDescription>}
        </DialogHeader>
        <div className="-mx-6 flex flex-col gap-4 overflow-y-auto px-6">
          {now.children}
          {text && (
            <div className="relative rounded-xl bg-muted py-3">
              <div className="absolute top-2 right-2">
                <CopyButton compact value={text} />
              </div>
              <CodeBlock text={text} label={now.title} />
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
