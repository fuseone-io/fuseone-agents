package connectortools

import (
	"context"
	"errors"
	"strconv"

	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/ticket"
)

// Claiming the execution and creating its first attempt, in one transaction,
// admitted by the fence over the instance's row (NT-020).

func (g *GraviteeAcceptRuntime) claimTicket(
	ctx context.Context, instance string, call engine.Call, snapshot GraviteeSnapshot,
) (GraviteeAttempt, bool, error) {
	approvedRef := ticket.ContentRef{
		Ref: call.ApprovalEvidence.Ref, Digest: call.ApprovalEvidence.Digest,
	}
	if _, _, err := g.tickets.AwaitApproval(ctx, ticket.ApprovalInput{
		Ref: call.Ticket.Ref, RunID: call.RunID, AtSeq: call.ApprovalAtSeq,
		Snapshot: approvedRef, At: call.At,
	}); err != nil {
		return GraviteeAttempt{}, false, err
	}
	started := call.At.UTC()
	owner := "invoke:" + string(call.RunID) + ":" + strconv.FormatInt(call.Seq, 10)
	_, external, created, err := g.tickets.ClaimExecutionWithAttempt(ctx, ticket.ClaimAttemptInput{
		Claim: ticket.ClaimInput{
			Ref: call.Ticket.Ref, RunID: call.RunID,
			ApprovalAtSeq: call.ApprovalAtSeq, At: started,
		},
		Attempt: ticket.ExternalAttemptInput{
			IdemKey: call.IdemKey, Kind: graviteeAttemptKind, CallSeq: call.Seq,
			Instance: instance, Scope: call.Scope, ContractDigest: call.ContractDigest,
			TargetID: snapshot.SubscriptionID, DecidedBy: call.DecidedBy,
			NextCheckAt: started, DeadlineAt: started.Add(graviteeDeadline),
			ClaimedBy: owner, ClaimedUntil: started.Add(graviteeClaimLease),
		},
		Fence: g.fence,
	})
	if err != nil {
		return GraviteeAttempt{}, false, err
	}
	attempt, err := graviteeAttemptFromExternal(external)
	return attempt, created, err
}

// claimRefused is what a claim that created nothing answers: a reach that
// left is out of scope, what the fence could not read is an error, and any
// other refusal is the snapshot or the authority changing.
func claimRefused(err error) (engine.ToolResult, error) {
	switch {
	case errors.Is(err, ErrAttemptOutOfReach):
		return failed(CodeConnectorOutOfScope), nil
	case errors.Is(err, ErrAttemptFenceRead):
		return engine.ToolResult{}, err
	}
	return failed(CodeConnectorSnapshotChanged), nil
}
