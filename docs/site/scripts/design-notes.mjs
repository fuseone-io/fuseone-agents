// Which design notes the site publishes, in order, with their descriptions.
// Shared by the generator and by the check that reads its output.
export const designDocs = [
  ["PRD-001-fuseone-agents.md", "Product requirements and product vocabulary."],
  ["DP-001-data-protection.md", "Stored data, retention, erasure and boundaries."],
  ["OP-001-running-an-installation.md", "Installation and operation guide."],
  ["NT-001-integration-boundary-and-execution-model.md", "Where MCP ends and integration begins."],
  ["NT-002-remaining-work.md", "Remaining product work and ordering."],
  ["NT-003-conversational-authoring.md", "Authoring an agent by conversation."],
  ["NT-004-ledger-volume-and-paging.md", "Ledger volume, partitions and paging."],
  ["NT-005-interaction-channels.md", "Channels and their product boundaries."],
  ["NT-006-evaluating-agents.md", "Evaluating agents and simulation strategy."],
  ["NT-007-drawing-a-process.md", "Process canvas and authored stages."],
  ["NT-007-standing-approvals.md", "Standing approvals for agents that act on untrusted input."],
  ["NT-008-a-catalogue-by-shape.md", "Tool catalogue chosen by shape."],
  ["NT-009-governed-connectors.md", "Governed connector shapes and runtime boundary."],
  ["NT-010-the-shape-of-the-platform.md", "Topology, the run loop, layering and where data is written."],
  ["NT-011-durable-agent-execution-and-workflow-engines.md", "Durable agent execution and the workflow-engine boundary."],
  ["NT-012-governed-slack-tickets.md", "Governed Slack tickets and Gravitee subscription approval."],
  ["NT-013-software-factory-pilot.md", "A software factory of governed agent roles, piloted on this repository."],
  ["NT-014-governed-evidence-collection.md", "Collecting events from a declared source, with the coverage of every number stated."],
  ["NT-015-evaluation-datasets-and-experiments.md", "Versioned evaluation datasets and experiments, and what the corpus does today."],
  ["NT-016-judge-evaluators.md", "Judging an experiment's outputs with a rubric, as an opinion beside the structural verdict."],
  ["NT-017-terraform-provider.md", "Managing an installation's configuration from Terraform, and what the API needs first."],
  ["NT-018-authoring-workbench.md", "One screen to build an agent by conversation, rehearse it live, correct it and experiment."],
  ["NT-019-integrations-per-area.md", "Each area connects its own tool servers, model providers, connectors and channels."],
  ["NT-020-connector-reach-and-move.md", "Sharing connector tools with selected areas and moving connector instances between scopes."],
  ["NT-021-keycloak-clients.md", "Disabling and re-enabling managed Keycloak clients in one realm, under a person's decision."],
  ["NT-022-guarded-tools-and-notices.md", "Guarded platform writes, and agent notices to a Slack room the area chose."],
  ["NT-023-tools-a-run-can-use.md", "Not offering tools awaiting classification, and keeping reads reachable after their step."],
  ["NT-024-suggestions-from-server-hints.md", "Suggesting a classification from the hints an MCP server gives its own tools."],
  ["NT-025-process-proportional-to-risk.md", "How much process a change to this repository gets, by what it can break."],
  ["NT-026-who-may-ask-here.md", "Who may start an agent by mentioning it in a conversation, and the permission that asks."],
];

// Design notes left off the site on purpose. Leaving one out is a decision,
// so it is written here rather than inferred from the list above. A note
// listed here stays in the repository, and links to it point there.
//
// NT-002 is an ordering of remaining work written at a point in time; on an
// indexed site it reads as a current roadmap and a product commitment.
// NT-025 is about how this repository is changed, not about the product; on
// the product's site it reads as something an installation has to follow.
export const unpublishedDesignDocs = new Set([
  "NT-002-remaining-work.md",
  "NT-025-process-proportional-to-risk.md",
]);
