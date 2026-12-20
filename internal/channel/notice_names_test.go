package channel

import (
	"slices"
	"testing"
)

// Two rooms can each be told apart and still land on one name, when a label
// and a connection name are cut to fit each other. Neither is sealed: a name
// that means two rooms is one the model must never be offered.
func TestNamedDestinations_twoQualifiedNamesStillShared_leavesBothOut(t *testing.T) {
	t.Parallel()
	rooms := []Conversation{
		{Label: "x (a", Channel: "b", ID: "C1"},
		{Label: "x (a", Channel: "z", ID: "C9"},
		{Label: "x", Channel: "a (b", ID: "C1"},
		{Label: "x", Channel: "y", ID: "C8"},
	}
	var names []string
	for _, d := range namedDestinations(rooms) {
		names = append(names, d.Name)
	}
	if want := []string{"x (a (z C9)", "x (y C8)"}; !slices.Equal(names, want) {
		t.Fatalf("names = %q, want %q", names, want)
	}
}
