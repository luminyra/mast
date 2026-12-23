import { ErrorAlert } from "@luminyra/console/error-alert";
import { Button } from "@luminyra/console/ui/button";
import { InputGroup, InputGroupAddon, InputGroupInput, InputGroupText } from "@luminyra/console/ui/input-group";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { setPercent } from "@/lib/flag-flow";
import { editDraft, experimentsQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const steps = [10, 25, 50, 100];

// RolloutEdit changes how much of its audience a rule lets in, in the draft
// and without leaving the graph. percent is the draft's, and shown the one of
// the version that is drawn.
export function RolloutEdit({ flagKey, rule, percent, shown, onDone }: { flagKey: string; rule: string; percent: number; shown: number; onDone: () => void }) {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const id = useId();
  const [text, setText] = useState(String(percent));
  const value = Number(text);
  const good = text.trim() !== "" && value >= 0 && value <= 100;
  const measured = useQuery(experimentsQuery(scope)).data?.find((e) => e.flagKey === flagKey && e.state === "EXPERIMENT_STATE_RUNNING");
  const save = useMutation({
    mutationFn: () => editDraft(scope, (doc) => setPercent(doc, flagKey, rule, value)),
    meta: { inline: true },
    onSuccess: () => {
      toast.success(t("ways.savedDraft"), { action: { label: t("draft.review"), onClick: () => void navigate({ to: scope.to("draft") }) } });
      onDone();
    },
  });
  return (
    <form
      className="flex flex-col gap-2.5 border-t pt-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (good && value !== percent) save.mutate();
      }}
    >
      <label htmlFor={id} className="text-sm font-medium">
        {t("ways.percent")}
      </label>
      <div className="flex items-center gap-2">
        <InputGroup className="min-w-0 flex-1">
          <InputGroupInput id={id} inputMode="decimal" value={text} aria-invalid={!good} aria-describedby={`${id}-note`} onChange={(e) => setText(e.target.value)} />
          <InputGroupAddon align="inline-end">
            <InputGroupText>%</InputGroupText>
          </InputGroupAddon>
        </InputGroup>
        <Button type="submit" disabled={!good || value === percent || save.isPending}>
          {save.isPending && <Spinner data-icon="inline-start" />}
          {t("draft.save")}
        </Button>
      </div>
      <div className="flex gap-1.5">
        {steps.map((s) => (
          <Button key={s} type="button" size="sm" variant="outline" aria-pressed={value === s} className="flex-1 tabular-nums aria-pressed:border-brand-ink aria-pressed:text-brand-ink" onClick={() => setText(String(s))}>
            {s}%
          </Button>
        ))}
      </div>
      <p id={`${id}-note`} className={good ? "text-xs text-muted-foreground" : "text-xs text-destructive"}>
        {!good ? t("flags.badPercent") : percent !== shown ? t("ways.percentDraft", { percent }) : t("ways.percentNote")}
      </p>
      {measured && <p className="text-xs text-warning">{t("ways.measured", { name: measured.name })}</p>}
      <ErrorAlert error={save.error} onDone={save.reset} />
    </form>
  );
}
