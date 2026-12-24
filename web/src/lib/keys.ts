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

// isEnv tells whether mast takes env as an environment. TOML takes all of
// those without quotes.
const isEnv = (env: string) => /^[a-z0-9_-]{1,64}$/.test(env);

// keyEnvs are the environments to make a read-only key for, the open one
// first. That one is from the console's address, which may say anything.
export const keyEnvs = (env: string, envs: string[]) => [...new Set([env, ...envs])].filter(isEnv);

// keyLine is the line of a key in mast's configuration, under the app's
// [[apps]]. It throws for what is not an environment, which could bring a
// line of its own.
export function keyLine(kind: KeyKind, env: string, key: string): string {
  if (kind === "publish") return `keys = ["${key}"]`;
  if (!isEnv(env)) throw new Error("not an environment");
  return `read_keys.${env} = ["${key}"]`;
}

// keyName is what is shown of a configured key.
export const keyName = (k: AppKey) => `${prefix[k.kind]}…${k.end ?? ""}`;
