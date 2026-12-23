import i18next from "i18next";

import { reasonOf, statusReason } from "@/lib/errors";

// The text of an error is put together from a key that is only known when it
// comes, which the types of the catalogs cannot check; errors.test.ts does.
const write = i18next as unknown as { t: (key: string, vars?: Record<string, string>) => string };

// inWords is one of mast's sentences in the console's language, or as it
// came when the console has no words for it.
export function inWords(raw: string): string {
  const r = reasonOf(raw);
  return r ? write.t(`errors.${r.key}`, r.vars) : raw;
}

// failureInWords says why a request failed: by mast's sentence where it is
// known, and else by the kind of failure it is.
export function failureInWords(status: number, raw: string): string {
  if (reasonOf(raw)) return inWords(raw);
  // mast's own words are English already, and say more than the kind does.
  if (i18next.resolvedLanguage !== "zh" && raw && status > 0 && status < 500) return raw;
  return write.t(`errors.${statusReason(status)}`);
}
