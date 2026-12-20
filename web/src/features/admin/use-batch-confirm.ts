import { useState } from "react";
import type { Tool } from "@/features/admin/api";
import {
  loosened,
  serverWorded,
  type BatchRuling,
  type Loosened,
  type ServerWorded,
} from "@/features/admin/bulk-classify-model";

type Stage = "loosen" | "server" | null;

/** A batch and what each confirmation will say about it, fixed when it was asked. */
type Held = { rulings: BatchRuling[]; loose: Loosened[]; worded: ServerWorded[] };

const NOTHING: Held = { rulings: [], loose: [], worded: [] };

/**
 * The confirmations a batch crosses before it is sent, one at a time: a
 * ruling it would loosen, then a ruling it would make on a server's own word
 * (NT-024). Each is said on purpose; neither is a side effect of clearing a
 * queue.
 *
 * What each confirmation lists is judged once, when the batch is asked for,
 * and the batch sent is the one judged. Judged again from the catalogue on
 * screen, a refresh while a dialog is open (a row published by an older
 * worker drops the hints) could skip the server's confirmation, or list one
 * tool and send two.
 */
export function useBatchConfirm(tools: Tool[], send: (rulings: BatchRuling[]) => void) {
  const [held, setHeld] = useState<Held>(NOTHING);
  const [stage, setStage] = useState<Stage>(null);

  function next(batch: Held, passed: Stage) {
    if (passed === null && batch.loose.length > 0) return hold(batch, "loosen");
    if (passed !== "server" && batch.worded.length > 0) return hold(batch, "server");
    back();
    send(batch.rulings);
  }
  function hold(batch: Held, at: Stage) {
    setHeld(batch);
    setStage(at);
  }
  function back() {
    setHeld(NOTHING);
    setStage(null);
  }
  function judge(rulings: BatchRuling[], server: boolean): Held {
    const worded = server ? serverWorded(tools, rulings) : [];
    return { rulings, loose: loosened(tools, rulings), worded };
  }

  return {
    /** A batch to send; `server` when it accepts suggestions, which may be a server's word. */
    ask: (rulings: BatchRuling[], server = false) => next(judge(rulings, server), null),
    confirm: () => next(held, stage),
    back,
    loose: stage === "loosen" ? held.loose : [],
    worded: stage === "server" ? held.worded : [],
  };
}
