import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Textarea } from "@luminyra/console/ui/textarea";
import { Unsaved } from "@luminyra/console/unsaved";
import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { CodeBlock } from "@/components/diff-view";

// JSONEditor edits a document as text. It says at once where the text is
// no JSON; whether mast takes it shows when it is saved.
export function JSONEditor({ text, label, readOnly, onSave }: { text: string; label: string; readOnly?: boolean; onSave: (text: string) => Promise<unknown> }) {
  const { t } = useTranslation();
  const [value, setValue] = useState(text);
  const save = useMutation({ mutationFn: () => onSave(value), meta: { inline: true }, onSuccess: () => toast.success(t("draft.savedTo")) });
  if (readOnly) {
    return (
      <div className="-mx-6 flex flex-col gap-3">
        <div className="self-end px-6">
          <CopyButton value={text} />
        </div>
        <CodeBlock text={text} label={label} />
      </div>
    );
  }
  let broken = "";
  try {
    JSON.parse(value);
  } catch (e) {
    broken = (e as Error).message;
  }
  const dirty = value !== text;
  return (
    <div className="flex flex-col gap-4">
      <Unsaved dirty={dirty} />
      <Textarea aria-label={label} aria-invalid={!!broken} value={value} spellCheck={false} onChange={(e) => setValue(e.target.value)} className="min-h-80 font-mono text-[12.5px]! leading-5 [tab-size:2]" />
      <ErrorAlert error={broken ? t("draft.notJSON", { reason: broken }) : save.error} onDone={save.reset} />
      <div className="flex flex-wrap items-center gap-2">
        <Button disabled={!dirty || !!broken || save.isPending} onClick={() => save.mutate()}>
          {save.isPending && <Spinner />}
          {t("draft.save")}
        </Button>
        {dirty && (
          <Button variant="ghost" onClick={() => { setValue(text); save.reset(); }}>
            {t("common.discard")}
          </Button>
        )}
        <span className="ml-auto">
          <CopyButton value={value} />
        </span>
      </div>
    </div>
  );
}
