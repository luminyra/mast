// A line of a diff, with its number on each side it is on.
export interface Line {
  kind: "add" | "del" | "same";
  old?: number;
  new?: number;
  text: string;
}

export interface Hunk {
  header: string;
  lines: Line[];
}

export interface Diff {
  hunks: Hunk[];
  added: number;
  removed: number;
}

const split = (text: string) => (text === "" ? [] : text.replace(/\n$/, "").split("\n"));

// diffLines compares two texts line by line, by their longest common
// subsequence, and keeps a few unchanged lines around what changed.
export function diffLines(from: string, to: string, context = 3): Diff {
  const a = split(from);
  const b = split(to);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let end = 0;
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const lines: Line[] = [];
  const same = (i: number, j: number) => lines.push({ kind: "same", old: i + 1, new: j + 1, text: a[i] });
  for (let i = 0; i < start; i++) same(i, i);

  const n = a.length - start - end;
  const m = b.length - start - end;
  // lcs[i][j] is the length of the longest common subsequence of what is
  // left from line i of a and line j of b.
  const width = m + 1;
  const lcs = new Uint32Array((n + 1) * width);
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i * width + j] = a[start + i] === b[start + j] ? lcs[(i + 1) * width + j + 1] + 1 : Math.max(lcs[(i + 1) * width + j], lcs[i * width + j + 1]);
    }
  }
  let i = 0;
  let j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && a[start + i] === b[start + j]) {
      same(start + i++, start + j++);
    } else if (i < n && (j === m || lcs[(i + 1) * width + j] >= lcs[i * width + j + 1])) {
      lines.push({ kind: "del", old: start + i + 1, text: a[start + i++] });
    } else {
      lines.push({ kind: "add", new: start + j + 1, text: b[start + j++] });
    }
  }
  for (let k = end; k > 0; k--) same(a.length - k, b.length - k);

  const near = new Set<number>();
  lines.forEach((l, at) => {
    if (l.kind !== "same") for (let k = at - context; k <= at + context; k++) near.add(k);
  });
  const hunks: Hunk[] = [];
  lines.forEach((l, at) => {
    if (!near.has(at)) return;
    if (!near.has(at - 1) || hunks.length === 0) hunks.push({ header: "", lines: [] });
    hunks[hunks.length - 1].lines.push(l);
  });
  for (const h of hunks) h.header = `@@ -${range(h.lines, "old")} +${range(h.lines, "new")} @@`;
  return { hunks, added: lines.filter((l) => l.kind === "add").length, removed: lines.filter((l) => l.kind === "del").length };
}

function range(lines: Line[], side: "old" | "new"): string {
  const numbers = lines.map((l) => l[side]).filter((v) => v !== undefined);
  return numbers.length === 0 ? "0,0" : `${numbers[0]},${numbers.length}`;
}
