import type { Instance } from "./api.ts";

export type InstanceState = "current" | "behind" | "failing";
export const instanceStates: InstanceState[] = ["current", "behind", "failing"];

// instanceState says how an instance stands with the active release: it
// runs it, it refused it, or it has not taken it yet. Instances report
// when they take a release and not between, so one that is gone reads as
// behind once there is a newer release.
export function instanceState(i: Pick<Instance, "appliedVersion" | "rejectedVersion">, active: number): InstanceState {
  const applied = Number(i.appliedVersion);
  if (applied >= active) return "current";
  return Number(i.rejectedVersion) > applied ? "failing" : "behind";
}
