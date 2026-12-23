import { Badge } from "@luminyra/console/ui/badge";
import { useTranslation } from "react-i18next";

import type { ExperimentState } from "@/lib/api";
import type { Change } from "@/lib/doc";
import type { InstanceState } from "@/lib/instances";

const changeVariant = { added: "success", modified: "warning", removed: "destructive" } as const;

// ChangeBadge says how the draft changes a flag against what is live.
export function ChangeBadge({ change }: { change?: Change }) {
  const { t } = useTranslation();
  if (!change) return null;
  return <Badge variant={changeVariant[change]}>{t(`changes.${change}`)}</Badge>;
}

const instanceVariant = { current: "success", behind: "warning", failing: "destructive" } as const;

export function InstanceBadge({ state }: { state: InstanceState }) {
  const { t } = useTranslation();
  return <Badge variant={instanceVariant[state]}>{t(`instances.states.${state}`)}</Badge>;
}

const experimentStates = { EXPERIMENT_STATE_DRAFT: ["draft", "secondary"], EXPERIMENT_STATE_RUNNING: ["running", "success"], EXPERIMENT_STATE_PAUSED: ["paused", "warning"], EXPERIMENT_STATE_CONCLUDED: ["concluded", "outline"] } as const;

export function ExperimentBadge({ state }: { state: ExperimentState }) {
  const { t } = useTranslation();
  const [name, variant] = experimentStates[state] ?? experimentStates.EXPERIMENT_STATE_DRAFT;
  return <Badge variant={variant} className="h-6 px-2.5">{t(`experiments.states.${name}`)}</Badge>;
}
