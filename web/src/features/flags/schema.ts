import type { TFunction } from "i18next";
import { z } from "zod";

import { flagTypes, listConditions, validKey } from "@/lib/doc";
import { type FlagForm, goodValue } from "@/lib/flag-form";

export type FormValues = FlagForm & { key: string };

const list = z.array(z.string());

// flagSchema checks what the form can tell before mast does: names that
// are missing or taken twice, values of another type, and variants that
// are not there. taken are the keys in use when a flag is made.
export function flagSchema(t: TFunction, taken: string[] | null) {
  return z
    .object({
      key: z.string(),
      description: z.string(),
      type: z.enum(flagTypes),
      variants: z.array(z.object({ name: z.string(), value: z.string() })),
      default: z.string(),
      serverOnly: z.boolean(),
      salt: z.string(),
      bucketBy: z.string(),
      after: z.string(),
      before: z.string(),
      requires: z.array(z.object({ flag: z.string(), variants: list })),
      rules: z.array(
        z.object({
          id: z.string(),
          conditions: z.array(z.object({ attr: z.enum([...listConditions, "attribute"]), name: z.string(), values: list })),
          version: z.string(),
          percent: z.string(),
          mode: z.enum(["serve", "split"]),
          serve: z.string(),
          split: z.array(z.object({ variant: z.string(), weight: z.string() })),
        }),
      ),
      killed: z.boolean(),
    })
    .superRefine((f, ctx) => {
      const bad = (message: string, ...path: (string | number)[]) => ctx.addIssue({ code: "custom", message, path });
      if (taken) {
        if (!validKey(f.key.trim())) bad(t("flags.badKey"), "key");
        else if (taken.includes(f.key.trim())) bad(t("flags.taken"), "key");
      }
      const names = new Set<string>();
      if (f.variants.length === 0) bad(t("flags.needVariant"), "variants");
      f.variants.forEach((v, i) => {
        const name = v.name.trim();
        if (!name) bad(t("form.required"), "variants", i, "name");
        else if (names.has(name)) bad(t("form.duplicate"), "variants", i, "name");
        names.add(name);
        if (!goodValue(f.type, v.value)) bad(t("flags.badValue", { type: t(`flags.types.${f.type}`) }), "variants", i, "value");
      });
      const variant = (name: string, ...path: (string | number)[]) => {
        if (!name) bad(t("form.required"), ...path);
        else if (!names.has(name)) bad(t("flags.noVariant"), ...path);
      };
      variant(f.default, "default");
      if (f.after && f.before && f.before <= f.after) bad(t("flags.badWindow"), "before");
      f.requires.forEach((p, i) => {
        if (!p.flag) bad(t("form.required"), "requires", i, "flag");
      });
      const ids = new Set<string>();
      f.rules.forEach((r, i) => {
        const id = r.id.trim();
        if (!id) bad(t("form.required"), "rules", i, "id");
        else if (ids.has(id)) bad(t("form.duplicate"), "rules", i, "id");
        ids.add(id);
        r.conditions.forEach((c, n) => {
          if (c.attr === "attribute" && !c.name.trim()) bad(t("form.required"), "rules", i, "conditions", n, "name");
          if (c.values.length === 0) bad(t("flags.needValue"), "rules", i, "conditions", n, "values");
        });
        const percent = r.percent.trim();
        if (percent && !(Number(percent) >= 0 && Number(percent) <= 100)) bad(t("flags.badPercent"), "rules", i, "percent");
        if (r.mode === "serve") variant(r.serve, "rules", i, "serve");
        else {
          if (!r.split.some((w) => Number(w.weight) > 0)) bad(t("flags.needWeight"), "rules", i, "mode");
          r.split.forEach((w, n) => {
            variant(w.variant, "rules", i, "split", n, "variant");
            if (!/^\d{1,7}$/.test(w.weight.trim()) || Number(w.weight) > 1_000_000) bad(t("flags.badWeight"), "rules", i, "split", n, "weight");
          });
        }
      });
    });
}
