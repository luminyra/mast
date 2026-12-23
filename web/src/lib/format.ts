import { localeOf } from "@luminyra/console/lib/format";

export { formatIn, relative, time, when } from "@luminyra/console/lib/format";

// shortSHA writes a digest's first twelve characters, as git does a hash.
export function shortSHA(sha: string | undefined): string {
  return sha ? sha.slice(0, 12) : "—";
}

// count writes a number briefly: one decimal at most, and none when it is
// zero, as 45M, 1.2M and 32k.
export function count(n: number): string {
  const short = (v: number, unit: string) => Number(v.toFixed(1)).toString() + unit;
  if (Math.abs(n) >= 1e9) return short(n / 1e9, "B");
  if (Math.abs(n) >= 1e6) return short(n / 1e6, "M");
  if (Math.abs(n) >= 1e4) return short(n / 1e3, "k");
  return n.toLocaleString(undefined, { maximumFractionDigits: 2 });
}

export const percent = (v: number, digits = 2) => `${(v * 100).toLocaleString(undefined, { maximumFractionDigits: digits })}%`;

// signed writes a difference with its sign, a minus as −.
export const signed = (v: number, write: (v: number) => string) => (v > 0 ? "+" : v < 0 ? "−" : "") + write(Math.abs(v));

// pValue writes a p-value to three places, and one too small for them as
// such.
export const pValue = (p: number) => (p < 0.001 ? "< 0.001" : p.toFixed(3));

// goDuration reads a duration as Go writes it, such as "2h0m0s", without
// its empty parts: "2h".
export const goDuration = (d: string) => d.replace(/(?<=[hm])0[ms](0s)?$/, "") || d;

// bucketLabel names a point of a metric series: the hour in the browser's
// zone, or the UTC day its bucket is.
export function bucketLabel(iso: string, granularity: "hour" | "day", full = false): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  if (granularity === "day") return d.toLocaleDateString(localeOf(), { ...(full ? { weekday: "short" } : {}), month: "short", day: "numeric", timeZone: "UTC" });
  return full ? d.toLocaleString(localeOf(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : d.toLocaleTimeString(localeOf(), { hour: "2-digit", minute: "2-digit" });
}
