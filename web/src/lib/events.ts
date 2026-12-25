import type { StoredEvent } from "@/lib/api";

// origin says who an event is from. Only a service of the platform gets a
// source such as platform:till; "app" marks what an app reported under a name
// that a platform service uses too, such as till.payment.succeeded.
export function origin(e: Pick<StoredEvent, "name" | "source">): "platform" | "app" | undefined {
  if (e.source.startsWith("platform:")) return "platform";
  return /^(lark|murmur|till|ward)\./.test(e.name) ? "app" : undefined;
}
