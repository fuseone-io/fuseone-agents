import { useState } from "react";
import type { RulingLevel, Tool } from "@/features/admin/api";
import { blankRuling, startRulingFromTool } from "@/features/admin/classify-dialog-model";
import type { Ruling } from "@/features/admin/classify-fields";
import type { RulingOffer } from "@/features/admin/classify-offer";

const BLANK: Ruling = blankRuling();

/** The answers being written in the classify dialog, and at which level. */
export function useRulingForm(tool: Tool | null, offer: RulingOffer) {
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
  // Whether the effect on the form is the server's word (NT-024). Cleared
  // the moment the person picks an effect themselves.
  const [fromServer, setFromServer] = useState(false);
  const identity = tool ? `${tool.toolId}@${tool.digest ?? ""}` : null;

  if (identity !== judging) {
    setJudging(identity);
    const starting = offer === "owner" ? "owner" : "platform";
    setLevel(starting);
    setRuling(tool ? startRulingFromTool(tool, starting) : BLANK);
    setFromServer(false);
  }
  // Each level starts from its own ruling, never the one just shown.
  const switchLevel = (next: RulingLevel) => {
    setLevel(next);
    if (tool) setRuling(startRulingFromTool(tool, next));
    setFromServer(false);
  };
  // An edit to the effect is the person's own answer, whatever filled it.
  const edit = (next: Ruling) => {
    if (next.effect !== ruling.effect) setFromServer(false);
    setRuling(next);
  };
  const fill = (next: Ruling, server: boolean) => {
    setRuling(next);
    setFromServer(server);
  };

  return { ruling, edit, fill, fromServer, level, switchLevel };
}
