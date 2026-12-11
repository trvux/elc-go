package alert

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"
)

// sendTimeout bounds one channel's send, so a hung provider cannot pile up goroutines.
const sendTimeout = 10 * time.Second

// flappingNote goes on the last opening message of the hour: the reader learns why the next ones stay quiet.
const flappingNote = "\n(Lỗi này đang chập chờn, nên tạm ngưng báo lại lỗi này trong 1 giờ.)"

// Channel is one way to reach people. Send either reaches everyone it can and returns nil, or
// returns what failed; it never makes the caller wait longer than the ctx it is given.
type Channel interface {
	Name() string
	Send(ctx context.Context, text string) error
}

// Budgeted is a channel that knows how long its whole send may take (each recipient has its own
// limit), so the Notifier uses that instead of the general sendTimeout.
type Budgeted interface {
	Budget() time.Duration
}

// Notifier sends an alert to every channel when a Tracker says it is news.
type Notifier struct {
	channels []Channel
	tracker  *Tracker
	log      *zap.Logger
	now      func() time.Time
	timeout  time.Duration // one send; sendTimeout unless a test shortens it
	wg       sync.WaitGroup

	mu    sync.Mutex
	tails []chan struct{} // per channel: closed when the last send queued for it is over
}

func NewNotifier(channels []Channel, tracker *Tracker, log *zap.Logger) *Notifier {
	return &Notifier{channels: channels, tracker: tracker, log: log, now: time.Now, timeout: sendTimeout, tails: make([]chan struct{}, len(channels))}
}

// Report says what state one incident is in now, with the words to use if that is news.
// It returns at once: the sending happens in the background, so a slow Zalo never delays email
// nor the code that noticed the problem. Within one channel messages go out in the order reported,
// so "it is back" never arrives before "it broke".
func (n *Notifier) Report(ctx context.Context, key string, down bool, text string) {
	// One lock from the decision to the queue: two reports of one key cannot swap places in between.
	n.mu.Lock()
	defer n.mu.Unlock()
	switch n.tracker.Observe(key, down, n.now()) {
	case None:
		return
	case OpenedFlapping:
		text += flappingNote
	}
	// The stream or request that noticed may end before the alert is out; the alert must not.
	ctx = context.WithoutCancel(ctx)
	for i, channel := range n.channels {
		after, done := n.tails[i], make(chan struct{})
		n.tails[i] = done
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			defer close(done)
			if after != nil {
				<-after
			}
			n.send(ctx, channel, key, text)
		}()
	}
}

// Wait returns when every send started so far has finished: for shutdown and tests.
func (n *Notifier) Wait() { n.wg.Wait() }

// WaitTimeout is Wait with a limit, for shutdown: a stuck provider must not hold the process
// open. It reports whether every send finished in time.
func (n *Notifier) WaitTimeout(d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		n.wg.Wait()
		close(done)
	}()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}

func (n *Notifier) send(ctx context.Context, channel Channel, key, text string) {
	name := channel.Name()
	// A bug in one provider's code must not take the whole server down with it.
	defer func() {
		if r := recover(); r != nil {
			n.log.Error("alert channel panicked", zap.String("channel", name), zap.String("incident", key), zap.Any("panic", r))
		}
	}()
	limit := n.timeout
	if b, ok := channel.(Budgeted); ok {
		limit = b.Budget()
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := channel.Send(ctx, text); err != nil {
		// A failed alert is itself worth knowing, but there is nobody else to tell.
		n.log.Warn("alert not delivered", zap.String("channel", name), zap.String("incident", key), zap.Error(err))
		return
	}
	// Proof the alert went out, without asking the recipient; no text or recipient in the log.
	n.log.Info("alert delivered", zap.String("channel", name), zap.String("incident", key))
}
