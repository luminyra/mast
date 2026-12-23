import type { Instance } from "./api.ts";

export type InstanceState = "current" | "behind" | "failing";
export const instanceStates: InstanceState[] = ["current", "behind", "failing"];

// instanceState says how an instance stands with the active release: it
// runs it, it refused it, or it has not taken it yet.
export function instanceState(i: Pick<Instance, "appliedVersion" | "rejectedVersion">, active: number): InstanceState {
  const applied = Number(i.appliedVersion);
  if (applied >= active) return "current";
  return Number(i.rejectedVersion) > applied ? "failing" : "behind";
}

// worst is how several instances stand together: as the worst of them.
export const worst = (states: InstanceState[]): InstanceState => (states.includes("failing") ? "failing" : states.includes("behind") ? "behind" : "current");

// rejectedFlag is the flag an instance stumbled on, read from what the SDK
// said: "vane: invalid document: flags.search.semantic.rules[0]: …" names
// search.semantic. Keys may have dots, so what follows one is told by name.
export const rejectedFlag = (reason: string): string | undefined => /\bflags\.([\w\-.]+?)(?:\.(?:rules|variants|default|requires|type|salt|bucket_by|after|before|killed)\b|[:\s]|$)/.exec(reason)?.[1];
