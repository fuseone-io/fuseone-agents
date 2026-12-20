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
  // How many other versions the dialog showed when the person chose the
  // effect (null: the form still holds where it started), and whether a
  // choice was cleared because another version appeared since.
  const [chosenWith, setChosenWith] = useState<number | null>(null);
  const [withdrawn, setWithdrawn] = useState(false);
  const identity = tool ? `${tool.toolId}@${tool.digest ?? ""}` : null;

  const start = (next: Ruling, chosen: number | null) => {
    setRuling(next);
    setChosenWith(chosen);
    setWithdrawn(false);
  };
  const chose = (next: Ruling) => start(next, otherVersions);
  // Where the form starts is nobody's choice: recorded only once the person
  // has seen every version the comparison shows, as the button waits for it.
  if (identity !== judging) {
    setJudging(identity);
    const starting = offer === "owner" ? "owner" : "platform";
    setLevel(starting);
    start(tool ? startRulingFromTool(tool, starting) : BLANK, null);
  }
  /*
    A ruling judges every version the dialog showed. An effect chosen while it
    showed fewer (by hand, from the platform's suggestion or from the server's
    word, NT-024) was never a judgement of the version that appeared since, so
    it is cleared rather than recorded for it. Not held behind a disabled
    button: picking the same effect again would change nothing on the form and
    stay refused. The person chooses anew, for every version.
  */
  if (chosenWith !== null && otherVersions > chosenWith) {
    setChosenWith(otherVersions);
    if (ruling.effect !== BLANK.effect) {
      setRuling({ ...ruling, effect: BLANK.effect });
      setWithdrawn(true);
    }
  }
  // Each level starts from its own ruling, never the one just shown.
  const switchLevel = (next: RulingLevel) => {
    setLevel(next);
    if (tool) start(startRulingFromTool(tool, next), null);
  };
  // A new effect is a new choice; the other fields leave the choice alone.
  const edit = (next: Ruling) => (next.effect !== ruling.effect ? chose(next) : setRuling(next));

  return { ruling, edit, fill: chose, withdrawn, level, switchLevel };
}
