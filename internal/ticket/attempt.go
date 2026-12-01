package ticket

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
)

// ExternalAttemptInput contains only the safe, durable coordinates needed to
// recover an external effect. Credentials and request bodies never belong in
// this record.
type ExternalAttemptInput struct {
	IdemKey        string
	Kind           string
	CallSeq        int64
	Instance       string
	Scope          domain.Scope
	ContractDigest string
	TargetID       string
	DecidedBy      domain.UserID
	NextCheckAt    time.Time
	DeadlineAt     time.Time
	ClaimedBy      string
	ClaimedUntil   time.Time
}

type ClaimAttemptInput struct {
	Claim   ClaimInput
	Attempt ExternalAttemptInput
	// Fence admits the first attempt inside the transaction that creates it.
	// Required: there is no value that turns it off (NT-020).
	Fence AttemptFence
}

// Querier reads inside the transaction the fence is asked in.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

/*
AttemptFence admits the first attempt of an execution (NT-020, the attempt
fence). It is asked only on the path that creates the attempt, after a stored
one would have been returned and before the claim and the insert, in the same
transaction: whatever it locks is held until the attempt commits. q is that
transaction, or nil in the in-memory store, which has none. A refusal rolls the
claim back and is returned as it came.
*/
type AttemptFence interface {
	Admit(ctx context.Context, q Querier, attempt ExternalAttemptInput) error
}

type ExternalAttempt struct {
	ExternalAttemptInput
	Execution Execution
	CreatedAt time.Time
	UpdatedAt time.Time
}

func validateClaimAttempt(in ClaimAttemptInput) error {
	if err := validateClaim(in.Claim); err != nil {
		return err
	}
	if in.Fence == nil {
		return errors.New("ticket: an external attempt needs a fence to admit it")
	}
	a := in.Attempt
	if strings.TrimSpace(a.IdemKey) == "" || strings.TrimSpace(a.Kind) == "" ||
		a.CallSeq <= 0 || strings.TrimSpace(a.Instance) == "" || !a.Scope.Valid() ||
		strings.TrimSpace(a.ContractDigest) == "" || strings.TrimSpace(a.TargetID) == "" ||
		a.DecidedBy == "" || a.NextCheckAt.IsZero() ||
		a.DeadlineAt.Before(a.NextCheckAt) || strings.TrimSpace(a.ClaimedBy) == "" ||
		!a.ClaimedUntil.After(in.Claim.At) {
		return errors.New("ticket: incomplete external attempt")
	}
	return nil
}

func attemptFor(execution Execution, in ClaimAttemptInput) ExternalAttempt {
	return ExternalAttempt{
		ExternalAttemptInput: in.Attempt,
		Execution:            execution,
		CreatedAt:            in.Claim.At.UTC(),
		UpdatedAt:            in.Claim.At.UTC(),
	}
}

func sameExternalAttempt(a ExternalAttempt, b ExternalAttempt) bool {
	return a.IdemKey == b.IdemKey && a.Kind == b.Kind && a.CallSeq == b.CallSeq &&
		a.Instance == b.Instance && a.Scope == b.Scope &&
		a.ContractDigest == b.ContractDigest && a.TargetID == b.TargetID &&
		a.DecidedBy == b.DecidedBy && a.DeadlineAt.Equal(b.DeadlineAt) &&
		a.Execution == b.Execution
}
