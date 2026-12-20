import { describe, expect, it } from "vitest";
import { detailOf, summaryOf } from "@/features/runs/step-story";
import type { Step } from "@/lib/api/client";

it("names a late effect correction as recovered audit evidence", () => {
  const line = detailOf({
    seq: 12,
    kind: "effect_reconciled",
    at: "2026-09-12T12:00:00Z",
    hash: "h",
    payload: { tool: "gravitee.apim.accept_subscription", for_seq: 7 },
  } as Step);

  expect(line).toEqual({
    key: "runs.storyEffectReconciledAt",
    values: { seq: 7 },
  });
});

/*
What a finished run says in the trail.

The exception is the author's words and the trail says the agent asserted
them, never that anything checked: the condition is a sentence about the
world, and the platform has no way to evaluate one.
*/

describe("a run that stopped where the author said it would", () => {
  it("quotes the exception, and keeps what the agent said about it", () => {
    // The author's words, and the trail says the agent asserted them rather
    // than that anything checked: the condition is a sentence about the
    // world, and the platform has no way to evaluate one.
    const line = detailOf({
      seq: 9,
      kind: "run_finished",
      at: "2026-08-14T12:00:00Z",
      payload: {
        outcome: "Procurei pelos dois e-mails.",
        stopped_by: "não encontrar o cliente",
      },
    } as never);

    expect(line.key).toBe("runs.stoppedByException");
    expect(line.values).toMatchObject({ what: "não encontrar o cliente" });
  });

  it("does not infer why an old run finished", () => {
    const line = detailOf({
      seq: 9,
      kind: "run_finished",
      at: "2026-08-14T12:00:00Z",
      payload: { outcome: "Respondi e encerrei." },
    } as never);

    expect(line.key).toBe("runs.finishedWithOutcome");
    expect(line.values).toMatchObject({ outcome: "Respondi e encerrei." });
  });

  it("says no tool call finished the run only when the ledger recorded it", () => {
    const line = detailOf({
      seq: 9,
      kind: "run_finished",
      at: "2026-08-14T12:00:00Z",
      payload: { outcome: "Respondi e encerrei.", reason: "no_tool_call" },
    } as never);

    expect(line.key).toBe("runs.finishedByNoToolCallWithOutcome");
    expect(line.values).toMatchObject({ outcome: "Respondi e encerrei." });
  });

  it("says the explicit finish action ended the run when recorded", () => {
    const line = detailOf({
      seq: 9,
      kind: "run_finished",
      at: "2026-08-14T12:00:00Z",
      payload: { outcome: "Diagnóstico concluído.", reason: "finish_tool" },
    } as never);

    expect(line.key).toBe("runs.finishedByFinishWithOutcome");
    expect(line.values).toMatchObject({ outcome: "Diagnóstico concluído." });
  });
});

describe("a run finished since the answer moved", () => {
  it("says the answer is held rather than reading an old run as silence", () => {
    // Blank would be the story of an agent that finished saying nothing, which
    // is a different run from one whose answer is in the content store.
    expect(
      detailOf({
        seq: 4,
        kind: "run_finished",
        at: "2026-08-18T12:00:00Z",
        hash: "h",
        payload: { outcome_ref: "content:run-1:4" },
      } as Step),
    ).toEqual({ key: "runs.outcomeStored" });
  });

  it("says no tool call finished the run and the answer is held when recorded", () => {
    expect(
      detailOf({
        seq: 4,
        kind: "run_finished",
        at: "2026-08-18T12:00:00Z",
        hash: "h",
        payload: { outcome_ref: "content:run-1:4", reason: "no_tool_call" },
      } as Step),
    ).toEqual({ key: "runs.finishedByNoToolCallStored" });
  });

  it("says the answer is held after an explicit finish action", () => {
    expect(
      detailOf({
        seq: 4,
        kind: "run_finished",
        at: "2026-08-18T12:00:00Z",
        hash: "h",
        payload: { outcome_ref: "content:run-1:4", reason: "finish_tool" },
      } as Step),
    ).toEqual({ key: "runs.finishedByFinishStored" });
  });
});

describe("a run parked because the model only returned text", () => {
  it("says a person must inspect the missing finish action", () => {
    expect(
      detailOf({
        seq: 7,
        kind: "parked",
        at: "2026-08-20T12:00:00Z",
        hash: "h",
        payload: { reason: "no_finish_action" },
      } as Step),
    ).toEqual({ key: "runs.storyNoFinishAction" });
  });
});

describe("a run parked because repeated reads found nothing new", () => {
  it("names the tool, repeated bytes, cache use and result digest", () => {
    expect(
      detailOf({
        seq: 21,
        kind: "parked",
        at: "2026-08-27T12:00:00Z",
        hash: "h",
        payload: {
          reason: "investigation_stalled",
          investigation: {
            tool: "outline.fetch",
            calls: 3,
            result_bytes: 20_480,
            cached_calls: 1,
            result_digest: "sha256:abc123",
          },
        },
      } as Step),
    ).toEqual({
      key: "runs.storyInvestigationStalled",
      values: {
        tool: "outline.fetch",
        calls: 3,
        bytes: "20 KiB",
        cached: 1,
        digest: "sha256:abc123",
      },
    });
  });
});

describe("a run parked by a ceiling", () => {
  it("names the budget dimension instead of making a zero-cost run look impossible", () => {
    const line = detailOf({
      seq: 63,
      kind: "gate_decided",
      at: "2026-08-20T12:00:00Z",
      hash: "h",
      payload: {
        tool: "grafana.query_prometheus",
        verdict: "block",
        rule: "budget",
        breached: "steps",
        budget: { micros: 1_000_000, steps: 60 },
        committed: { steps: 60 },
        estimate: { tool_calls: 1, steps: 1 },
        projected: { steps: 61 },
      },
    } as never);

    expect(line.key).toBe("runs.storyBudgetExceededSteps");
    expect(line.values).toMatchObject({
      used: "61",
      ceiling: "60",
      already: "60",
      requested: "1",
    });
  });
});

describe("a duplicated effect", () => {
  it("points to the recorded source when the ledger carries it", () => {
    const line = detailOf({
      seq: 8,
      kind: "gate_decided",
      at: "2026-08-25T12:00:00Z",
      hash: "h",
      payload: {
        tool: "github.create_issue",
        verdict: "duplicate",
        rule: "idempotency",
        duplicate: { run_id: "run-old", seq: 17 },
      },
    } as never);

    expect(line.key).toBe("runs.storyDuplicateSource");
    expect(line.values).toMatchObject({ run: "run-old", seq: 17 });
  });

  it("falls back to the stable Gate explanation when old entries have no source", () => {
    const line = detailOf({
      seq: 8,
      kind: "gate_decided",
      at: "2026-08-25T12:00:00Z",
      hash: "h",
      payload: {
        tool: "github.create_issue",
        verdict: "duplicate",
        rule: "idempotency",
      },
    } as never);

    expect(line.key).toBe("gate.duplicate");
  });

  it("does not render a bogus step zero when a source is malformed", () => {
    const line = detailOf({
      seq: 8,
      kind: "gate_decided",
      at: "2026-08-25T12:00:00Z",
      hash: "h",
      payload: {
        tool: "github.create_issue",
        verdict: "duplicate",
        rule: "idempotency",
        duplicate: { run_id: "run-old", seq: 0 },
      },
    } as never);

    expect(line.key).toBe("gate.duplicate");
  });
});

describe("a cached tool result", () => {
  it("says the server was not called for this answer", () => {
    const step = {
      seq: 8,
      kind: "tool_returned",
      at: "2026-08-22T12:00:00Z",
      hash: "h",
      payload: {
        tool: "grafana.query_prometheus",
        cached: true,
        cached_from_run: "run-original",
        cached_from_seq: 4,
      },
    } as never;

    expect(detailOf(step)).toEqual({
      key: "runs.storyToolCached",
      values: { run: "run-original", seq: 4 },
    });
    expect(summaryOf(step)).toEqual({
      key: "runs.summaryToolCached",
      values: { tool: "grafana.query_prometheus" },
    });
  });
});

describe("budget reconciliation", () => {
  it("does not invent zero spend when nothing was charged or released", () => {
    const step = {
      seq: 7,
      kind: "budget_reconciled",
      at: "2026-08-22T12:00:00Z",
      hash: "h",
      payload: {},
    } as never;

    expect(detailOf(step)).toEqual({ key: "runs.storyBudgetReconciled" });
    expect(summaryOf(step)).toEqual({ key: "runs.storyBudgetReconciled" });
  });

  it("names released reservation separately from actual spend", () => {
    const step = {
      seq: 7,
      kind: "budget_reconciled",
      at: "2026-08-22T12:00:00Z",
      hash: "h",
      payload: { released_micros: 42_000 },
    } as never;

    expect(detailOf(step)).toEqual({
      key: "runs.storyReleased",
      values: { released: expect.any(String) },
    });
  });

  it("keeps real spend when the reconciled step carries it", () => {
    const step = {
      seq: 7,
      kind: "budget_reconciled",
      at: "2026-08-22T12:00:00Z",
      hash: "h",
      cost: { micros: 12_000 },
      payload: { released_micros: 30_000 },
    } as never;

    expect(detailOf(step)).toEqual({
      key: "runs.storySpentReleased",
      values: { spent: expect.any(String), released: expect.any(String) },
    });
    expect(summaryOf(step)).toEqual({
      key: "runs.storyReconciledWith",
      values: { spent: expect.any(String) },
    });
  });
});

describe("a context tool result", () => {
  it("links the result to the source run and artifact digest", () => {
    const step = {
      seq: 8,
      kind: "tool_returned",
      at: "2026-08-22T12:00:00Z",
      hash: "h",
      payload: {
        tool: "$fuseone.context.read",
        context: {
          name: "triage_summary",
          source_run: "run-source",
          digest: "sha256:abc123",
        },
      },
    } as never;

    expect(detailOf(step)).toEqual({
      key: "runs.storyToolContext",
      values: {
        name: "triage_summary",
        run: "run-source",
        digest: "sha256:abc123",
      },
    });
    expect(summaryOf(step)).toEqual({
      key: "runs.summaryToolContext",
      values: { tool: "$fuseone.context.read" },
    });
  });
});

describe("a planned turn", () => {
  it("shows prompt composition as measured content, not cost", () => {
    const line = detailOf({
      seq: 2,
      kind: "planned",
      at: "2026-08-22T12:00:00Z",
      hash: "h",
      payload: {
        prompt: {
          unit: "content_bytes",
          total: 4096,
          instructions: 512,
          input: 128,
          tool_results: 2048,
        },
      },
    } as never);

    expect(line).toEqual({
      key: "runs.storyPromptComposition",
      values: {
        total: "4 KiB",
        instructions: "512 B",
        input: "128 B",
        toolResults: "2 KiB",
      },
    });
  });

  it("names a model substitution ahead of routine prompt composition", () => {
    const line = detailOf({
      seq: 2,
      kind: "planned",
      at: "2026-10-27T14:00:00Z",
      hash: "h",
      payload: {
        model: "opus-5-5",
        servedModel: "opus-5",
        prompt: { unit: "content_bytes", total: 4096 },
      },
    } as never);

    expect(line).toEqual({
      key: "runs.storyModelSubstituted",
      values: { requested: "opus-5-5", served: "opus-5" },
    });
  });
});

describe("a planned turn that could not offer part of the pack", () => {
  // The payload records what the prompt left out; a trail that keeps that
  // only in JSON explains nothing to the operator reading the story (#150).
  it("names the tools ahead of model substitution and prompt composition", () => {
    const line = detailOf({
      seq: 2,
      kind: "planned",
      at: "2026-10-27T14:00:00Z",
      hash: "h",
      payload: {
        model: "opus-5-5",
        servedModel: "opus-5",
        prompt: { unit: "content_bytes", total: 4096, instructions: 512 },
        unavailableTools: ["grafana.query_loki_logs", "grafana.list_datasources"],
      },
    } as never);

    expect(line).toEqual({
      key: "runs.storyUnavailableTools",
      values: {
        tools: "grafana.query_loki_logs, grafana.list_datasources",
      },
    });
  });
});

describe("a planned turn after the run moved past a step", () => {
  // The envelope narrowed because the run advanced, not because anything
  // broke — and a narrowing nothing narrates reads exactly like an outage
  // to the operator tracing missing tools (#152). The fixture carries a
  // model substitution and a prompt composition too, so the movement is
  // proven to outrank both, not merely to render when it is alone.
  it("says which step the run is at and which tools are behind it", () => {
    const line = detailOf({
      seq: 8,
      kind: "planned",
      at: "2026-10-27T17:00:00Z",
      hash: "h",
      payload: {
        node: "Aprofundar IP",
        model: "opus-5-5",
        servedModel: "opus-5",
        prompt: { unit: "content_bytes", total: 4096, instructions: 512 },
        closedTools: ["grafana.list_datasources"],
      },
    } as never);

    expect(line).toEqual({
      key: "runs.storyClosedTools",
      values: { step: "Aprofundar IP", tools: "grafana.list_datasources" },
    });
  });

  it("lets a genuine outage outrank the routine narrowing", () => {
    const line = detailOf({
      seq: 8,
      kind: "planned",
      at: "2026-10-27T17:00:00Z",
      hash: "h",
      payload: {
        node: "Aprofundar IP",
        closedTools: ["grafana.list_datasources"],
        unavailableTools: ["grafana.query_loki_logs"],
      },
    } as never);

    expect(line.key).toBe("runs.storyUnavailableTools");
  });
});

describe("a planned turn with tools nobody has classified (NT-023)", () => {
  // Withheld until an administrator classifies them: the one absence a
  // reader can fix, so it outranks the routine narrowing of the envelope.
  it("names the tools awaiting a classification", () => {
    const line = detailOf({
      seq: 8,
      kind: "planned",
      at: "2026-12-20T17:00:00Z",
      hash: "h",
      payload: {
        node: "Aprofundar IP",
        closedTools: ["grafana.list_datasources"],
        awaitingRuling: ["cloud.execute"],
      },
    } as never);

    expect(line).toEqual({
      key: "runs.storyAwaitingRuling",
      values: { tools: "cloud.execute" },
    });
  });

  it("lets a server that is gone outrank a missing classification", () => {
    const line = detailOf({
      seq: 8,
      kind: "planned",
      at: "2026-12-20T17:00:00Z",
      hash: "h",
      payload: {
        awaitingRuling: ["cloud.execute"],
        unavailableTools: ["grafana.query_loki_logs"],
      },
    } as never);

    expect(line.key).toBe("runs.storyUnavailableTools");
  });
});
