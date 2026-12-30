package ledger

import (
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

var (
	// ErrSeqConflict means another writer already claimed that sequence
	// number. It is the in-memory equivalent of the primary key violation on
	// run_steps, and it is how single-writer is enforced (PRD NF-15).
	ErrSeqConflict = errors.New("ledger: sequence already claimed by another writer")
	// ErrIdemConflict means the same idempotency key was already recorded.
	// It wraps the domain sentinel so a consumer above the stores can match
	// it without importing this package.
	ErrIdemConflict = fmt.Errorf("ledger: idempotency key already used: %w", domain.ErrIdemConflict)
	// ErrKeyClosed means a refusal closed the key this opening carries
	// (NT-026). It wraps the domain sentinel for the same reason.
	ErrKeyClosed = fmt.Errorf("ledger: idempotency key closed by a refusal: %w", domain.ErrKeyClosed)

	ErrNotFound = domain.ErrRunNotFound
)
