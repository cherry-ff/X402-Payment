package migrations

import (
	"reflect"
	"testing"
)

func TestSplitStatements(t *testing.T) {
	input := `
		CREATE TABLE foo (id INT);

		CREATE TABLE bar (id INT);
	`

	got := splitStatements(input)
	want := []string{
		"CREATE TABLE foo (id INT)",
		"CREATE TABLE bar (id INT)",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected statements: %#v", got)
	}
}
