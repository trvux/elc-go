package alert

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type flaky struct {
	ids []string
	err error
}

func (f *flaky) get(context.Context) ([]string, error) { return f.ids, f.err }

func TestUnionMergesStaticAndDynamicWithoutDuplicates(t *testing.T) {
	d := &flaky{ids: []string{"b", "c", "a"}}
	got, err := Union([]string{"a", "b"}, d.get, zap.NewNop())(context.Background())
	if err != nil || !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestUnionDatabaseErrorStillSendsToStaticIdsAndTheLastGoodList(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	d := &flaky{ids: []string{"x", "y"}}
	to := Union([]string{"s"}, d.get, zap.New(core))
	if got, _ := to(context.Background()); !slices.Equal(got, []string{"s", "x", "y"}) {
		t.Fatalf("first: %v", got)
	}
	d.ids, d.err = nil, errors.New("database is down")
	got, err := to(context.Background())
	if err != nil || !slices.Equal(got, []string{"s", "x", "y"}) {
		t.Fatalf("while the database is down: %v, %v", got, err)
	}
	if logs.Len() != 1 {
		t.Fatalf("%d log lines for one failure, want 1", logs.Len())
	}
}

func TestUnionDatabaseErrorBeforeAnyGoodListStillSendsToStatic(t *testing.T) {
	d := &flaky{err: errors.New("database is down")}
	got, err := Union([]string{"s"}, d.get, zap.NewNop())(context.Background())
	if err != nil || !slices.Equal(got, []string{"s"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

// An empty answer is an answer: the last admin was removed, so the list really is empty.
func TestUnionAnEmptyGoodAnswerReplacesTheLastList(t *testing.T) {
	d := &flaky{ids: []string{"x"}}
	to := Union(nil, d.get, zap.NewNop())
	_, _ = to(context.Background())
	d.ids = nil
	if got, _ := to(context.Background()); len(got) != 0 {
		t.Fatalf("got %v after everyone was removed", got)
	}
	d.err = errors.New("down")
	if got, _ := to(context.Background()); len(got) != 0 {
		t.Fatalf("got %v: the last good list was empty", got)
	}
}

func TestUnionWithoutADynamicSourceIsTheStaticList(t *testing.T) {
	got, err := Union([]string{"s"}, nil, zap.NewNop())(context.Background())
	if err != nil || !slices.Equal(got, []string{"s"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
