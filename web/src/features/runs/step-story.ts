import {
  eventChainLine,
  eventsWithheldLine,
} from "@/features/runs/event-chain-story";
import { effectOf, verdictOf } from "@/features/runs/step-verb";
import { explainRule } from "@/lib/gate-rules";
import {
  formatBytes,
  formatCost,
  formatDurationMs,
  formatMicros,
  formatTokens,
} from "@/lib/format";
import type { Step, StepKind } from "@/lib/api/client";

/**
 * What each step says about itself.
 *
 * The trail is read by an operator working out what to do next and by an
 * auditor working out what happened, so every line states a fact with its
 * number rather than a category: "R$ 0,003 consumidos · R$ 0,047 devolvidos",
 * never "orçamento atualizado".
 */

const TITLES: Record<StepKind, string> = {
  run_started: "runs.storyStarted",
  planned: "runs.storyProposed",
  gate_decided: "runs.storyGateDecided",
  budget_reserved: "runs.storyBudgetReserved",
  tool_called: "runs.storyToolCalled",
  tool_returned: "runs.storyToolReturned",
  effect_reconciled: "runs.storyEffectReconciled",
  budget_reconciled: "runs.storyBudgetReconciled",
  approval_requested: "runs.storyAwaitingHuman",
  approval_decided: "runs.storyHumanDecided",
  resumed: "runs.storyResumed",
  abandoned: "runs.storyAbandoned",
  compensation_started: "runs.nodeCompensationStarted",
  compensated: "runs.nodeCompensated",
  failed: "runs.storyFailed",
  parked: "runs.storyParked",
  run_finished: "runs.storyFinished",
  model_fallback: "runs.storyFellBack",
  work_item_claimed: "runs.storyWorkItemClaimed",
  work_item_linked: "runs.storyWorkItemLinked",
  world_awaited: "runs.storyWorldAwaitedTitle",
  world_supplied: "runs.storyWorldSuppliedTitle",
  rehearsal_decided: "runs.storyRehearsalDecided",
  replay_diverged: "runs.storyReplayDivergedTitle",
};

const VERDICT_CHIP: Record<string, { text: string; className: string }> = {
  allow: { text: "verdict.allow", className: "bg-success-surface text-success" },
  constrain: {
    text: "verdict.constrain",
    className: "bg-warning-surface text-warning",
  },
  require_approval: {
    text: "verdict.require_approval",
    className: "bg-warning-surface text-warning",
  },
  block: { text: "verdict.block", className: "bg-danger-surface text-danger" },
  duplicate: {
    text: "verdict.duplicate",
    className: "bg-muted text-muted-foreground",
  },
};

const PARKED: Record<string, string> = {
  budget_exhausted: "runs.ceilingHit",
  no_progress: "runs.storyInsisted",
  fallback_unrehearsed: "runs.storyFallbackUnrehearsed",
  no_finish_action: "runs.storyNoFinishAction",
};

export interface Chip {
  text: string;
  pill?: boolean;
  className?: string;
}

export function titleOf(step: Step): string {
  return TITLES[step.kind];
}

export function chipsOf(step: Step): Chip[] {
  const payload = (step.payload ?? {}) as Record<string, unknown>;
  const chips: Chip[] = [];

  if (typeof payload.tool === "string") chips.push({ text: payload.tool });
  const effect = effectOf(step);
  if (effect && effect !== "read" && step.kind === "tool_called") {
    chips.push({
      text: effect,
      pill: true,
      className: "bg-warning-surface text-warning",
    });
  }
  if (typeof payload.model === "string") chips.push({ text: payload.model });

  const verdict = verdictOf(step);
  if (verdict && VERDICT_CHIP[verdict]) {
    chips.push({ ...VERDICT_CHIP[verdict], pill: true });
  }
  for (const label of step.labels ?? []) {
    chips.push({
      text: label,
      pill: true,
      className: "bg-warning-surface text-warning",
    });
  }
  return chips;
}

/**
 * A line to render: which sentence, and what to put in it.
 *
 * Not a formatted string, because this module has no React context and cannot
 * translate. Returning the words would mean returning them in one language —
 * which is what it did, and why an English installation read "gatilho cron"
 * under an English title.
 */
export type Line = { key: string; values?: Record<string, unknown> };

/** Nothing to say. */
const NOTHING: Line = { key: "" };

export function detailOf(step: Step): Line {
  const payload = (step.payload ?? {}) as Record<string, unknown>;

  switch (step.kind) {
    case "planned": {
      // The absence outranks the routine composition: a prompt that could
      // not offer part of the pack is the fact the reader is looking for.
      const unavailable = unavailableLine(payload);
      if (unavailable) return unavailable;
      // Then the tools held back until an administrator classifies them:
      // the absence a reader can actually fix (NT-023).
      const awaiting = awaitingRulingLine(payload);
      if (awaiting) return awaiting;
      // Then the envelope narrowed by forward movement — deliberate, but
      // indistinguishable from an outage unless the trail says so (#152).
      const closed = closedToolsLine(payload);
      if (closed) return closed;
      const substitution = modelSubstitutionLine(payload);
      if (substitution) return substitution;
      const prompt = promptLine(payload);
      return prompt ?? NOTHING;
    }

    case "run_started":
      // A run an event opened says where it stands in its chain (#203).
      return (
        eventChainLine(payload) ??
        (typeof payload.trigger === "string"
          ? { key: "runs.storyTrigger", values: { trigger: payload.trigger } }
          : NOTHING)
      );

    case "gate_decided": {
      // Never "runs.storyRefused": the rule is named and explained, so the
      // reader knows what to change. An allowed call has no rule to explain —
      // it says which effect was inside which pack, which is the fact an
      // auditor is checking.
      if (payload.verdict === "duplicate") {
        const source = duplicateSource(payload.duplicate);
        if (source) {
          return {
            key: "runs.storyDuplicateSource",
            values: { run: source.run, seq: source.seq },
          };
        }
      }
      const rule = typeof payload.rule === "string" ? payload.rule : "";
      const budget = budgetLine(payload);
      if (rule === "budget" && budget) return budget;
      const explained = explainRule(rule);
      if (explained) return { key: explained };
      const effect = effectOf(step);
      return effect
        ? { key: "runs.storyEffectInPack", values: { effect } }
        : NOTHING;
    }

    case "budget_reserved":
      return typeof payload.micros === "number"
        ? { key: "runs.storyHeld", values: { amount: formatMicros(payload.micros) } }
        : NOTHING;

    case "budget_reconciled": {
      const released =
        typeof payload.released_micros === "number"
          ? payload.released_micros
          : 0;
      const spent = step.cost?.micros ?? 0;
      if (spent <= 0 && released <= 0) return { key: "runs.storyBudgetReconciled" };
      if (spent <= 0) {
        return {
          key: "runs.storyReleased",
          values: { released: formatMicros(released) },
        };
      }
      return {
        key: "runs.storySpentReleased",
        values: { spent: formatCost(step.cost), released: formatMicros(released) },
      };
    }

    case "tool_returned":
      if (payload.failed) {
        return { key: "runs.storyToolFailed", values: { code: payload.error_code ?? "" } };
      }
      if (isContextArtifact(payload.context)) {
        return {
          key: "runs.storyToolContext",
          values: {
            name: payload.context.name,
            run: payload.context.source_run,
            digest: payload.context.digest,
          },
        };
      }
      if (payload.cached) {
        return {
          key: "runs.storyToolCached",
          values: {
            run: payload.cached_from_run ?? "",
            seq: payload.cached_from_seq ?? "",
          },
        };
      }
      return NOTHING;

    case "effect_reconciled":
      return payload.failed
        ? {
            key: "runs.storyEffectReconciledFailed",
            values: { seq: payload.for_seq ?? "", code: payload.error_code ?? "" },
          }
        : {
            key: "runs.storyEffectReconciledAt",
            values: { seq: payload.for_seq ?? "" },
          };

    case "approval_decided":
      return {
        key: payload.approved ? "runs.storyApprovedBy" : "runs.storyRefusedBy",
        values: { who: payload.by ?? "—" },
      };

    // A live rehearsal's author answers for the world and decides as the approver
    // would (NT-018 phase 4); the answer itself stays in the content store.
    case "world_awaited":
      return { key: "runs.storyWorldAwaited", values: { tool: typeof payload.tool === "string" ? payload.tool : "" } };

    case "world_supplied":
      return { key: "runs.storyWorldSupplied", values: { who: payload.by ?? "—" } };

    case "rehearsal_decided":
      return {
        key: payload.approved ? "runs.storyRehearsalApprovedBy" : "runs.storyRehearsalRefusedBy",
        values: { who: payload.by ?? "—" },
      };

    // A replayed case's first call off its recorded world (NT-018 phase 5).
    case "replay_diverged":
      return {
        key: `runs.storyReplayDiverged_${typeof payload.divergence === "string" ? payload.divergence : "extra"}`,
        values: { tool: typeof payload.tool === "string" ? payload.tool : "", position: typeof payload.position === "number" ? payload.position : 0 },
      };

    case "model_fallback":
      return fallbackLine(payload);

    case "work_item_claimed":
      return {
        key: "runs.storyWorkItemClaimedDetail",
        values: { ref: typeof payload.ref === "string" ? payload.ref : "" },
      };

    case "work_item_linked":
      // A pull request recorded as another name of the claimed card (#204).
      return {
        key: "runs.storyWorkItemLinkedDetail",
        values: {
          alias: typeof payload.alias === "string" ? payload.alias : "",
          root: typeof payload.root === "string" ? payload.root : "",
        },
      };

    case "parked": {
      const reason = typeof payload.reason === "string" ? payload.reason : "";
      const investigation = payload.investigation;
      if (
        reason === "investigation_stalled" &&
        investigation !== null &&
        typeof investigation === "object"
      ) {
        const facts = investigation as Record<string, unknown>;
        return {
          key: "runs.storyInvestigationStalled",
          values: {
            tool: facts.tool ?? "",
            calls: facts.calls ?? 0,
            bytes: formatBytes(
              typeof facts.result_bytes === "number" ? facts.result_bytes : 0,
            ),
            cached: facts.cached_calls ?? 0,
            digest: facts.result_digest ?? "",
          },
        };
      }
      // A reason this console does not know is shown as it came. The trail
      // outlives the console, and hiding a word it has not learned yet would
      // be the console editing history.
      return { key: PARKED[reason] ?? reason };
    }

    case "failed":
      return {
        key: typeof payload.message === "string"
          ? payload.message
          : String(payload.code ?? ""),
      };

    case "run_finished": {
      // The step's own exception, when the agent said that is why it stopped.
      // Quoted rather than paraphrased: they are the author's words, and the
      // trail says the agent asserted them rather than that anything checked.
      const stopped =
        typeof payload.stopped_by === "string" ? payload.stopped_by : "";
      // Two eras. A run recorded before the answer moved carries it inline; one
      // recorded since carries a reference, because the answer restates what
      // the agent read and had to live where an erasure can reach it. Rendering
      // the second as an empty line would report that the agent finished
      // silently.
      const inline =
        typeof payload.outcome === "string" ? payload.outcome : "";
      const held = typeof payload.outcome_ref === "string" && payload.outcome_ref;
      const reason = typeof payload.reason === "string" ? payload.reason : "";
      if (stopped) {
        const outcome = inline;
        return { key: "runs.stoppedByException", values: { what: stopped, outcome } };
      }
      // Outranks how the run closed: the reader looking at the end of a
      // chain is asking why the next agent never started (#203).
      const withheld = eventsWithheldLine(payload);
      if (withheld) return withheld;
      if (reason === "no_tool_call") {
        return inline
          ? { key: "runs.finishedByNoToolCallWithOutcome", values: { outcome: inline } }
          : held
            ? { key: "runs.finishedByNoToolCallStored" }
            : { key: "runs.finishedByNoToolCall" };
      }
      if (reason === "finish_tool") {
        return inline
          ? { key: "runs.finishedByFinishWithOutcome", values: { outcome: inline } }
          : held
            ? { key: "runs.finishedByFinishStored" }
            : { key: "runs.finishedByFinish" };
      }
      return inline
        ? { key: "runs.finishedWithOutcome", values: { outcome: inline } }
        : held
          ? { key: "runs.outcomeStored" }
          : NOTHING;
    }

    default:
      return NOTHING;
  }
}

// The switch, both pairs and the failure that caused it: the record the
// Trust Center weighs this run's evidence apart by.
function fallbackLine(payload: Record<string, unknown>): Line {
  const pair = (value: unknown) => {
    const p = record(value);
    return `${p.provider ?? ""}/${p.model ?? ""}`;
  };
  return {
    key: "runs.storyFellBackDetail",
    values: {
      from: pair(payload.from),
      to: pair(payload.to),
      code: record(payload.failure).code ?? "",
    },
  };
}

function budgetLine(payload: Record<string, unknown>): Line | undefined {
  const breached = typeof payload.breached === "string" ? payload.breached : "";
  const budget = record(payload.budget);
  const committed = record(payload.committed);
  const estimate = record(payload.estimate);
  const projected = record(payload.projected);
  if (!breached || !budget || !projected) return undefined;

  const dim = budgetDimension(breached);
  if (!dim) return undefined;

  const ceiling = dim.read(budget);
  const used = dim.read(projected);
  if (ceiling <= 0 || used <= 0) return undefined;

  return {
    key: dim.key,
    values: {
      used: dim.format(used),
      ceiling: dim.format(ceiling),
      already: dim.format(dim.read(committed)),
      requested: dim.format(dim.read(estimate)),
    },
  };
}

function modelSubstitutionLine(payload: Record<string, unknown>): Line | undefined {
  const requested = payload.model;
  const served = payload.servedModel;
  if (
    typeof requested !== "string" ||
    typeof served !== "string" ||
    served === requested
  ) {
    return undefined;
  }
  return {
    key: "runs.storyModelSubstituted",
    values: { requested, served },
  };
}

function closedToolsLine(payload: Record<string, unknown>): Line | undefined {
  const raw = payload.closedTools;
  if (!Array.isArray(raw)) return undefined;
  const tools = raw.filter((tool): tool is string => typeof tool === "string");
  if (tools.length === 0) return undefined;
  return {
    key: "runs.storyClosedTools",
    values: {
      step: typeof payload.node === "string" ? payload.node : "",
      tools: tools.join(", "),
    },
  };
}

function awaitingRulingLine(
  payload: Record<string, unknown>,
): Line | undefined {
  const raw = payload.awaitingRuling;
  if (!Array.isArray(raw)) return undefined;
  const tools = raw.filter((tool): tool is string => typeof tool === "string");
  if (tools.length === 0) return undefined;
  return { key: "runs.storyAwaitingRuling", values: { tools: tools.join(", ") } };
}

function unavailableLine(payload: Record<string, unknown>): Line | undefined {
  const raw = payload.unavailableTools;
  if (!Array.isArray(raw)) return undefined;
  const tools = raw.filter((tool): tool is string => typeof tool === "string");
  if (tools.length === 0) return undefined;
  return { key: "runs.storyUnavailableTools", values: { tools: tools.join(", ") } };
}

function promptLine(payload: Record<string, unknown>): Line | undefined {
  const prompt = record(payload.prompt);
  if (prompt.unit !== "content_bytes") return undefined;

  const total = numberField(prompt, "total");
  if (total <= 0) return undefined;

  return {
    key: "runs.storyPromptComposition",
    values: {
      total: formatBytes(total),
      instructions: formatBytes(numberField(prompt, "instructions")),
      input: formatBytes(numberField(prompt, "input")),
      toolResults: formatBytes(numberField(prompt, "tool_results")),
    },
  };
}

type RawRecord = Record<string, unknown>;

function record(value: unknown): RawRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as RawRecord)
    : {};
}

function numberField(value: RawRecord, key: string): number {
  const found = value[key];
  return typeof found === "number" && Number.isFinite(found) ? found : 0;
}

function budgetDimension(name: string):
  | {
      key: string;
      read: (value: RawRecord) => number;
      format: (value: number) => string;
    }
  | undefined {
  switch (name) {
    case "cost":
      return {
        key: "runs.storyBudgetExceededCost",
        read: (value) => numberField(value, "micros"),
        format: formatMicros,
      };
    case "tokens":
      return {
        key: "runs.storyBudgetExceededTokens",
        read: (value) => numberField(value, "tokens"),
        format: formatTokens,
      };
    case "tool calls":
      return {
        key: "runs.storyBudgetExceededToolCalls",
        read: (value) => numberField(value, "tool_calls"),
        format: formatTokens,
      };
    case "steps":
      return {
        key: "runs.storyBudgetExceededSteps",
        read: (value) => numberField(value, "steps"),
        format: formatTokens,
      };
    case "wall clock":
      return {
        key: "runs.storyBudgetExceededWallClock",
        read: (value) => numberField(value, "wall_clock_ms"),
        format: formatDurationMs,
      };
    default:
      return undefined;
  }
}

/** The one-line summary a folded step gets in the opened list. */
export function summaryOf(step: Step): Line {
  const payload = (step.payload ?? {}) as Record<string, unknown>;
  const tool = typeof payload.tool === "string" ? payload.tool : "";
  const verdict = verdictOf(step);

  switch (step.kind) {
    case "planned":
      return { key: "runs.summaryProposed", values: { tool } };
    case "gate_decided":
      return {
        key: verdict === "allow" ? "runs.summaryAllowed" : "runs.summaryDecided",
        values: { tool },
      };
    case "tool_called":
      return { key: "runs.summaryToolCalled", values: { tool } };
    case "tool_returned":
      if (isContextArtifact(payload.context)) {
        return { key: "runs.summaryToolContext", values: { tool } };
      }
      return payload.cached
        ? { key: "runs.summaryToolCached", values: { tool } }
        : { key: "runs.summaryToolReturned", values: { tool } };
    case "effect_reconciled":
      return { key: "runs.storyEffectReconciled", values: { tool } };
    case "budget_reserved":
      return typeof payload.tokens === "number"
        ? {
            key: "runs.summaryReservedTokens",
            values: { tokens: formatTokens(payload.tokens) },
          }
        : { key: "runs.storyBudgetReserved" };
    case "budget_reconciled":
      if ((step.cost?.micros ?? 0) <= 0) {
        return { key: "runs.storyBudgetReconciled" };
      }
      return {
        key: "runs.storyReconciledWith",
        values: { spent: formatCost(step.cost) },
      };
    default:
      return { key: TITLES[step.kind] };
  }
}

function duplicateSource(value: unknown): { run: string; seq: number } | null {
  if (!value || typeof value !== "object") return null;
  const source = value as Record<string, unknown>;
  if (
    typeof source.run_id !== "string" ||
    typeof source.seq !== "number" ||
    source.seq <= 0
  ) {
    return null;
  }
  return { run: source.run_id, seq: source.seq };
}

function isContextArtifact(value: unknown): value is {
  name: string;
  source_run: string;
  digest: string;
} {
  if (!value || typeof value !== "object") return false;
  const artifact = value as Record<string, unknown>;
  return (
    typeof artifact.name === "string" &&
    typeof artifact.source_run === "string" &&
    typeof artifact.digest === "string"
  );
}

/**
 * Renders a line. Empty key renders nothing, which is how a step with nothing
 * to add says so.
 *
 * Here rather than at each call site because there are three of them and the
 * shape is the module's, not the screen's.
 */
export function line(
  { key, values }: Line,
  t: (key: string, values?: Record<string, unknown>) => string,
): string {
  return key ? t(key, values) : "";
}
