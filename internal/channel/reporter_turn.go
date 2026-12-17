package channel

import "context"

/*
Turns says which replica sweeps now.

Every worker replica runs the sweep, and a sweep asks whether a message was
said before posting it and records the answer only after: two replicas in the
same pass both hear "not yet" and both post. The table's conflict clause keeps
the record single and cannot recall the second message. So a pass runs only on
the replica holding the turn, and a replica that cannot take it skips the pass:
the next tick, on whichever replica, finds whatever this one would have said.
*/
type Turns interface {
	// Exclusively runs fn if no other replica is inside it, and answers whether
	// it ran.
	Exclusively(ctx context.Context, fn func(context.Context) error) (bool, error)
}

// WithTurns makes the sweep wait its turn among replicas. Without it every
// pass runs, which is right only for a process that is the only sweeper.
func (r *Reporter) WithTurns(t Turns) *Reporter {
	r.turns = t
	return r
}

// Sweep says what has not been said, and answers how many messages left.
//
// A replica that is not given the turn says nothing and reports no failure:
// the pass it skipped is the one another replica is running.
func (r *Reporter) Sweep(ctx context.Context, limit int) (int, error) {
	if r.turns == nil {
		return r.sweep(ctx, limit)
	}
	sent := 0
	_, err := r.turns.Exclusively(ctx, func(ctx context.Context) error {
		n, err := r.sweep(ctx, limit)
		sent = n
		return err
	})
	return sent, err
}
