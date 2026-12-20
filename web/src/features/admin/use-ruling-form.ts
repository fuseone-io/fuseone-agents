import { useState } from "react";
import type { RulingLevel, Tool } from "@/features/admin/api";
import { blankRuling, startRulingFromTool } from "@/features/admin/classify-dialog-model";
import type { Ruling } from "@/features/admin/classify-fields";
import type { RulingOffer } from "@/features/admin/classify-offer";

const BLANK: Ruling = blankRuling();

/** The answers being written in the classify dialog, and at which level. */
export function useRulingForm(tool: Tool | null, offer: RulingOffer, otherVersions = 0) {
  /*
    Reset per tool, and started from what the level being recorded says.

    It once began blank and stayed mounted between tools: a destructive tool
    with only a reason filled in was submitted as `read`, the zero value, and
    one tool's answers could be signed for the next.

    Keyed by the digest as well as the id: a tool whose definition moved is a
    different thing to judge, and carrying the old answers into it is the exact
    mistake the digest exists to prevent.
  */
  const [ruling, setRuling] = useState<Ruling>(BLANK);
  const [judging, setJudging] = useState<string | null>(null);
  const [level, setLevel] = useState<RulingLevel>("platform");
  // Whose word the effect on the form is (NT-024): the person's, the
  // server's, or the server's taken back because another version appeared.
  const [source, setSource] = useState<"person" | "server" | "withdrawn">("person");
  const identity = tool ? `${tool.toolId}@${tool.digest ?? ""}` : null;

  if (identity !== judging) {
    setJudging(identity);
    const starting = offer === "owner" ? "owner" : "platform";
    setLevel(starting);
    setRuling(tool ? startRulingFromTool(tool, starting) : BLANK);
    setSource("person");
  }
  /*
    The server's word never rules on a version it may not describe. Once the
    comparison shows another, the effect it filled is taken back rather than
    held behind a disabled button: picking the same effect again would change
    nothing on the form and stay refused. The person chooses anew, for every
    version, and that choice is theirs.
  */
  if (source === "server" && otherVersions > 0) {
    setSource("withdrawn");
    setRuling({ ...ruling, effect: BLANK.effect });
  }
  // Each level starts from its own ruling, never the one just shown.
  const switchLevel = (next: RulingLevel) => {
    setLevel(next);
    if (tool) setRuling(startRulingFromTool(tool, next));
    setSource("person");
  };
  // An edit to the effect is the person's own answer, whatever filled it.
  const edit = (next: Ruling) => {
    if (next.effect !== ruling.effect) setSource("person");
    setRuling(next);
  };
  const fill = (next: Ruling, server: boolean) => {
    setRuling(next);
    setSource(server ? "server" : "person");
  };

  return { ruling, edit, fill, serverWithdrawn: source === "withdrawn", level, switchLevel };
}
