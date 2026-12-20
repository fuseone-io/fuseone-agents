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

/**
 * The confirmations a batch crosses before it is sent, one at a time: a
 * ruling it would loosen, then a ruling it would make on a server's own word
 * (NT-024). Each is said on purpose; neither is a side effect of clearing a
 * queue.
 */
export function useBatchConfirm(tools: Tool[], send: (rulings: BatchRuling[]) => void) {
  const [held, setHeld] = useState<BatchRuling[]>([]);
  const [fromServer, setFromServer] = useState(false);
  const [stage, setStage] = useState<Stage>(null);

  function next(rulings: BatchRuling[], server: boolean, passed: Stage) {
    if (passed === null && loosened(tools, rulings).length > 0) return hold(rulings, server, "loosen");
    if (passed !== "server" && server && serverWorded(tools, rulings).length > 0) {
      return hold(rulings, server, "server");
    }
    back();
    send(rulings);
  }
  function hold(rulings: BatchRuling[], server: boolean, at: Stage) {
    setHeld(rulings);
    setFromServer(server);
    setStage(at);
  }
  function back() {
    setHeld([]);
    setStage(null);
  }

  const loose: Loosened[] = stage === "loosen" ? loosened(tools, held) : [];
  const worded: ServerWorded[] = stage === "server" ? serverWorded(tools, held) : [];
  return {
    /** A batch to send; `server` when it accepts suggestions, which may be a server's word. */
    ask: (rulings: BatchRuling[], server = false) => next(rulings, server, null),
    confirm: () => next(held, fromServer, stage),
    back,
    loose,
    worded,
  };
}
