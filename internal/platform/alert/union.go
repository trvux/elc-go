package alert

import (
	"context"
	"slices"
	"sync"

	"go.uber.org/zap"
)

// Union is the Recipients for a list fixed at startup plus a list kept somewhere else (the
// database, once admins link their own Zalo). The fixed list is always included. When the other
// source fails it adds the last list it gave: the database is often down exactly when an alert
// matters, and the alert must still reach everyone known.
func Union(static []string, dynamic Recipients, log *zap.Logger) Recipients {
	var mu sync.Mutex
	var lastGood []string
	return func(ctx context.Context) ([]string, error) {
		out := slices.Clone(static)
		if dynamic != nil {
			ids, err := dynamic(ctx)
			mu.Lock()
			if err != nil {
				ids = lastGood
				log.Warn("alert: could not read the linked recipients, using the last list", zap.Error(err))
			} else {
				lastGood = slices.Clone(ids)
			}
			mu.Unlock()
			out = append(out, ids...)
		}
		seen := make(map[string]bool, len(out))
		return slices.DeleteFunc(out, func(id string) bool {
			dup := seen[id]
			seen[id] = true
			return dup
		}), nil
	}
}
