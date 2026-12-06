package alert

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type flaky struct {
	mu  sync.Mutex
	ids []string
	err error
}

func (f *flaky) get(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ids, f.err
}

func (f *flaky) set(ids []string, err error) {
	f.mu.Lock()
	f.ids, f.err = ids, err
	f.mu.Unlock()
}

// readyUnion is Union after its first background read, so a test decides what each read sees.
func readyUnion(static []string, d Recipients, log *zap.Logger) Recipients {
	to, loaded := union(static, d, log)
	<-loaded
	return to
}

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
	to := readyUnion([]string{"s"}, d.get, zap.New(core))
	if got, _ := to(context.Background()); !slices.Equal(got, []string{"s", "x", "y"}) {
		t.Fatalf("first: %v", got)
	}
	d.set(nil, errors.New("database is down"))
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
	to := readyUnion(nil, d.get, zap.NewNop())
	_, _ = to(context.Background())
	d.set(nil, nil)
	if got, _ := to(context.Background()); len(got) != 0 {
		t.Fatalf("got %v after everyone was removed", got)
	}
	d.set(nil, errors.New("down"))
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

// A database that hangs instead of refusing must not take the fixed chats down with it.
func TestUnionSlowDatabaseStillSendsToStaticIds(t *testing.T) {
	old := dynamicTimeout
	dynamicTimeout = 50 * time.Millisecond
	defer func() { dynamicTimeout = old }()
	hang := func(ctx context.Context) ([]string, error) { <-ctx.Done(); return nil, ctx.Err() }
	// the caller's own context is long: only Union's own limit can end the wait
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	got, err := Union([]string{"s"}, hang, zap.NewNop())(ctx)
	if err != nil || !slices.Equal(got, []string{"s"}) || time.Since(start) > 2*time.Second {
		t.Fatalf("got %v, %v after %v", got, err, time.Since(start))
	}
}

// After a restart there is no last good list yet: Union loads one in the background.
func TestUnionLoadsTheListAtStartSoTheFirstOutageStillHasIt(t *testing.T) {
	var calls atomic.Int32
	dyn := func(context.Context) ([]string, error) {
		if calls.Add(1) == 1 {
			return []string{"x"}, nil
		}
		return nil, errors.New("database is down")
	}
	to := Union([]string{"s"}, dyn, zap.NewNop())
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, _ := to(context.Background())
		if slices.Equal(got, []string{"s", "x"}) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the list read at start was never used: %v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestUnionIsSafeForConcurrentUse(t *testing.T) {
	var n atomic.Int32
	dyn := func(context.Context) ([]string, error) {
		if n.Add(1)%3 == 0 {
			return nil, errors.New("down")
		}
		return []string{"x", "y"}, nil
	}
	to := Union([]string{"s"}, dyn, zap.NewNop())
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if got, _ := to(context.Background()); len(got) == 0 || got[0] != "s" {
					t.Errorf("got %v", got)
				}
			}
		}()
	}
	wg.Wait()
}
