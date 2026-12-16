import { describe, expect, it } from "vitest";
import { diffLines, foldUnchanged } from "@/components/shared/text-diff-lines";

describe("two texts lined up", () => {
  it("keeps every line of both, in order, around a change in the middle", () => {
    const lines = diffLines("a\nb\nc\nd", "a\nx\nc\nd");
    expect(lines.filter((one) => one.kind !== "added").map((one) => one.text)).toEqual(["a", "b", "c", "d"]);
    expect(lines.filter((one) => one.kind !== "removed").map((one) => one.text)).toEqual(["a", "x", "c", "d"]);
  });

  // The beginning and the end may overlap when one text repeats a line.
  it("counts a repeated line once when one was added", () => {
    expect(diffLines("a\na", "a\na\na").map((one) => one.kind).sort()).toEqual(["added", "same", "same"]);
  });

  it("folds what is far from a change and says how much", () => {
    const was = Array.from({ length: 20 }, (_, i) => `line ${i}`);
    const now = was.map((line, i) => (i === 10 ? "changed" : line));
    expect(foldUnchanged(diffLines(was.join("\n"), now.join("\n")), 1)).toEqual([
      { kind: "folded", count: 9 },
      { kind: "same", text: "line 9" },
      { kind: "removed", text: "line 10" },
      { kind: "added", text: "changed" },
      { kind: "same", text: "line 11" },
      { kind: "folded", count: 8 },
    ]);
  });
});
