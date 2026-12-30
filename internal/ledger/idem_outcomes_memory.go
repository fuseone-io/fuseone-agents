package ledger

import (
	"context"

	"github.com/fuseone/agents/internal/domain"
)

// CloseKey is the Postgres rule in memory: under the one lock every append takes, a key a
// run opened answers that run, a closed key says so, and a free key is closed.
func (m *Memory) CloseKey(ctx context.Context, key string) (KeyOutcome, error) {
	if err := ctx.Err(); err != nil {
		return KeyOutcome{}, err
	}
	if key == "" {
		return KeyOutcome{}, errNoKey
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if run, ok := m.openedLocked(key); ok {
		return KeyOutcome{State: KeyOpened, Run: run}, nil
	}
	if _, closed := m.closed[key]; closed {
		return KeyOutcome{State: KeyWasClosed}, nil
	}
	m.closed[key] = struct{}{}
	return KeyOutcome{State: KeyClosedNow}, nil
}

// openableLocked refuses an opening under a closed key, as the trigger on run_steps does.
// Only an opening: a key is closed for an ask, and nothing but an opening answers one.
// Callers hold m.mu.
func (m *Memory) openableLocked(s domain.Step) error {
	if s.Kind != domain.StepRunStarted || s.IdemKey == "" {
		return nil
	}
	if _, closed := m.closed[s.IdemKey]; closed {
		return ErrKeyClosed
	}
	return nil
}

// openedLocked finds the run an opening under key started, in any of its steps, as
// Postgres answers it from the openings it claimed. RunByIdemKey and CloseKey both read it,
// so they cannot disagree about whose a key is. Callers hold m.mu.
func (m *Memory) openedLocked(key string) (domain.RunID, bool) {
	for _, steps := range m.runs {
		for _, step := range steps {
			if step.Kind == domain.StepRunStarted && step.IdemKey == key {
				return step.RunID, true
			}
		}
	}
	return "", false
}
