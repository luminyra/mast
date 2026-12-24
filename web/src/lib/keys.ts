import type { AppKey } from "@/lib/api";

// What a key may do: "read" syncs, evaluates and reports in one environment,
// "publish" changes flags too, in all of them.
export type KeyKind = AppKey["kind"];

const prefix = { read: "mr_", publish: "mk_" } as const;

// newKey makes a key as mast key does: 24 random bytes. It stays in the page:
// mast learns of it from its configuration.
export function newKey(kind: KeyKind): string {
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  return prefix[kind] + btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_");
}

// keyLine is the line of a key in mast's configuration, under the app's
// [[apps]]. An environment is lowercase letters, digits, - and _, which TOML
// takes without quotes.
export const keyLine = (kind: KeyKind, env: string, key: string) => `${kind === "read" ? `read_keys.${env}` : "keys"} = ["${key}"]`;

// keyName is what is shown of a configured key.
export const keyName = (k: AppKey) => `${prefix[k.kind]}…${k.end ?? ""}`;
