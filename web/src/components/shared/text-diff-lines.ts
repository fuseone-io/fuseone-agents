import { align } from "@/features/agents/align";

export type DiffLine = { kind: "same" | "added" | "removed"; text: string };
export type FoldedLine = DiffLine | { kind: "folded"; count: number };

/**
 * Two texts' lines, lined up. What both begin and end with is set aside first:
 * aligning costs the product of the lengths, and a schema of thousands of
 * lines usually differs in a few.
 */
export function diffLines(was: string, now: string): DiffLine[] {
  const a = was.split("\n");
  const b = now.split("\n");
  const most = Math.min(a.length, b.length);
  let head = 0;
  while (head < most && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < most - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;

  const before = a.slice(head, a.length - tail);
  const after = b.slice(head, b.length - tail);
  const same = (text: string): DiffLine => ({ kind: "same", text });
  return [
    ...a.slice(0, head).map(same),
    ...align(before, after).map((step) => ({
      kind: step.kind,
      text: step.kind === "added" ? after[step.bi!]! : before[step.ai!]!,
    })),
    ...a.slice(a.length - tail).map(same),
  ];
}

/** Keeps `context` unchanged lines around each change and counts the rest. */
export function foldUnchanged(lines: DiffLine[], context: number): FoldedLine[] {
  const near = new Set<number>();
  lines.forEach((line, at) => {
    if (line.kind === "same") return;
    for (let i = at - context; i <= at + context; i++) near.add(i);
  });
  const out: FoldedLine[] = [];
  lines.forEach((line, at) => {
    const last = out[out.length - 1];
    if (near.has(at)) out.push(line);
    else if (last?.kind === "folded") last.count++;
    else out.push({ kind: "folded", count: 1 });
  });
  return out;
}
