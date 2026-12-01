package admin

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Only a row that is not there is an instance nobody stores. A database that
// fails, or a context cancelled, is an error the caller sees as one: answered
// as a 404 it would tell the platform the instance does not exist.
func TestConnectorKey_onlyNoRowIsUnknown(t *testing.T) {
	t.Parallel()
	failure := errors.New("connection reset")
	for name, one := range map[string]struct {
		err     error
		unknown bool
	}{
		"no row":              {pgx.ErrNoRows, true},
		"a database error":    {failure, false},
		"a cancelled context": {context.Canceled, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := connectorKey(t.Context(), failingRow{err: one.err}, "edge")
			if errors.Is(err, ErrConnectorInstanceUnknown) != one.unknown {
				t.Fatalf("err = %v, unknown = %v, want %v", err, errors.Is(err, ErrConnectorInstanceUnknown), one.unknown)
			}
			if !one.unknown && !errors.Is(err, one.err) {
				t.Errorf("err = %v, want it to carry %v", err, one.err)
			}
		})
	}
}

type failingRow struct{ err error }

func (f failingRow) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, f.err
}
func (f failingRow) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, f.err }
func (f failingRow) QueryRow(context.Context, string, ...any) pgx.Row        { return errRow{err: f.err} }

type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }
