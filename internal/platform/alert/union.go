package alert

import (
	"context"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"
)

// dynamicTimeout is how long the second source gets. The channel's context is shared by every
// chat; a database that hangs must not use it up before the fixed chats are tried.
var dynamicTimeout = 2 * time.Second

// Union is the Recipients for a list fixed at startup plus a list kept somewhere else (the
// database, once admins link their own Zalo). The fixed list is always included. When the other
// source fails or is slow it adds the last list it gave: the database is often down exactly when
// an alert matters, and the alert must still reach everyone known. The first list is read in the
// background at construction, so a restart during an outage still has one.
func Union(static []string, dynamic Recipients, log *zap.Logger) Recipients {
	to, _ := union(static, dynamic, log)
	return to
}

// union also returns a channel closed when the first background read is over, for tests.
func union(static []string, dynamic Recipients, log *zap.Logger) (Recipients, <-chan struct{}) {
	loaded := make(chan struct{})
	var mu sync.Mutex
	timeout := dynamicTimeout
	var lastGood []string

	read := func(ctx context.Context) ([]string, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		ids, err := dynamic(ctx)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			lastGood = slices.Clone(ids)
			return ids, nil
		}
		return lastGood, err
	}
	if dynamic == nil {
		close(loaded)
	} else {
		go func() {
			defer close(loaded)
			ids, err := read(context.Background())
			if err != nil {
				log.Warn("alert: could not read the recipients kept elsewhere at start", zap.Error(err))
				return
			}
			log.Info("alert: recipients", zap.Int("fixed", len(static)), zap.Int("linked", len(ids)))
		}()
	}
	return func(ctx context.Context) ([]string, error) {
		out := slices.Clone(static)
		if dynamic != nil {
			ids, err := read(ctx)
			if err != nil {
				log.Warn("alert: could not read the recipients kept elsewhere, using the last list", zap.Error(err))
			}
			out = append(out, ids...)
		}
		seen := make(map[string]bool, len(out))
		return slices.DeleteFunc(out, func(id string) bool {
			dup := seen[id]
			seen[id] = true
			return dup
		}), nil
	}, loaded
}
