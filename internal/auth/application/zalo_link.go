package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/zalobot"
)

// ZaloPollBudget is the longest one Poll may take, lock wait included, before the messages it
// already read are finished and the link is read back. The HTTP handler must allow more.
const ZaloPollBudget = 28 * time.Second

const (
	zaloCodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // Crockford base32: no I, L, O, U
	zaloCodeLen      = 8                                  // 8 x 5 bits = 40 bits
	zaloCodeTTL      = 10 * time.Minute

	// Zalo's getUpdates does not keep messages for a later call: it only hands over what arrives
	// while a call is waiting (seen on production, 2026-12-07). So a Poll is a long wait, held
	// open while the admin sends the code, and the page starts the next one as soon as it ends.
	zaloPollWait    = 24              // at most this many seconds per getUpdates
	zaloNetMargin   = 3 * time.Second // left over each wait for the round trip, so the answer is not cut off
	zaloMinLeft     = zaloNetMargin + 2*time.Second
	zaloPollMaxMsgs = 20

	zaloMaxWrong  = 5
	zaloMuteFor   = time.Hour
	zaloMaxGuess  = 5 // codes read from one message
	zaloMuteSweep = 1000

	// Messages already read are gone from Zalo, so they are processed even if the poll's own
	// deadline has passed. Each message gets its own budget for the database, and each
	// confirmation its own for Zalo, so one slow call cannot starve the messages after it.
	zaloHandleBudget = 5 * time.Second
	zaloReplyBudget  = 5 * time.Second
	zaloStatusBudget = 3 * time.Second // the final read of the link, after the inbox
)

// A code is 4 + 4 characters, maybe split by a space or dash, maybe after "ELC".
var zaloCodePattern = regexp.MustCompile(`(?i)(?:(\belc[\s-]*)|\b)([0-9a-z]{4})[\s-]?([0-9a-z]{4})\b`)

// ZaloLinkService lets an admin link their Zalo to the alert bot with a one-time code.
// Nothing here listens on its own: while the admin's page waits, each Poll keeps one getUpdates
// open, and only then can Zalo hand a message over.
type ZaloLinkService struct {
	bot  domain.ZaloBot
	repo domain.ZaloLinkRepository
	log  *zap.Logger
	now  func() time.Time

	budget       time.Duration // whole Poll, lock wait included
	minRemaining time.Duration // after waiting for the lock, a getUpdates needs at least this much budget left
	margin       time.Duration // budget kept back from each getUpdates wait for the round trip
	second       time.Duration // one unit of the getUpdates wait; shorter in tests
	handleBudget time.Duration // per message: the database work
	replyBudget  time.Duration // per notice sent
	statusBudget time.Duration // the last read of the link
	// lock keeps two polls from reading the bot's inbox at once (a message read by one is gone
	// for the other). A channel, not a sync.Mutex, so waiting for it can give up with the budget.
	lock chan struct{}

	mu    sync.Mutex
	wrong map[string]*zaloWrong
	// linkedCh is closed (and replaced) each time a message links a chat, so a Poll waiting for
	// the lock hears at once that the holder read its message.
	linkedCh chan struct{}
}

type zaloWrong struct {
	count int
	until time.Time // muted until, once count reaches the limit
	reset time.Time // count is forgotten after this
}

func NewZaloLinkService(bot domain.ZaloBot, repo domain.ZaloLinkRepository, log *zap.Logger) *ZaloLinkService {
	if log == nil {
		log = zap.NewNop()
	}
	return &ZaloLinkService{
		bot: bot, repo: repo, log: log, now: time.Now,
		budget: ZaloPollBudget, minRemaining: zaloMinLeft, margin: zaloNetMargin, second: time.Second, handleBudget: zaloHandleBudget, replyBudget: zaloReplyBudget, statusBudget: zaloStatusBudget,
		lock:  make(chan struct{}, 1),
		wrong: map[string]*zaloWrong{}, linkedCh: make(chan struct{}),
	}
}

// WithBudget sets how long one Poll may take (default ZaloPollBudget). For tests and tuning.
func (s *ZaloLinkService) WithBudget(d time.Duration) *ZaloLinkService {
	s.budget = d
	return s
}

// NewCode makes the user's one-time code, replacing any earlier one. The code is shown once
// (ELC-XXXXXXXX); only its hash is kept.
func (s *ZaloLinkService) NewCode(ctx context.Context, userID string) (string, time.Time, error) {
	var raw [zaloCodeLen]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, fmt.Errorf("zalo link code: %w", err)
	}
	var b strings.Builder
	for _, x := range raw {
		b.WriteByte(zaloCodeAlphabet[x&31]) // 256 is a multiple of 32, so no bias
	}
	expires := s.now().Add(zaloCodeTTL)
	if err := s.repo.ReplaceCode(ctx, userID, zaloHash(b.String()), expires); err != nil {
		return "", time.Time{}, fmt.Errorf("zalo link code: %w", err)
	}
	return "ELC-" + b.String(), expires, nil
}

// Poll waits for what people send the bot, links every chat that sent a good code (to whichever
// admin the code belongs to, not just userID), and answers whether userID is linked, read from
// the database. It returns as soon as userID is linked, when a whole wait ends with nothing
// (Zalo's 408), when the budget is spent, or after 20 messages.
func (s *ZaloLinkService) Poll(ctx context.Context, userID string) (bool, error) {
	pollCtx, cancel := context.WithTimeout(ctx, s.budget)
	defer cancel()

	// Another poll holding the lock may use most of the budget. If we then have less left than a
	// long-poll needs, a getUpdates cut short by the deadline would look like Zalo not answering,
	// so the database (which the other poll fed) is the answer.
	acquired, waited := false, false
	select {
	case s.lock <- struct{}{}:
		acquired = true
	default:
		waited = true
	}
	for !acquired {
		ch := s.linkedChan()
		select {
		case s.lock <- struct{}{}:
			acquired = true
		case <-ch:
			// The holder linked someone. If it was this admin, say so now, not when its wait ends.
			gctx, gcancel := context.WithTimeout(context.WithoutCancel(ctx), s.statusBudget)
			linked, _, err := s.repo.GetLink(gctx, userID)
			gcancel()
			if err == nil && linked {
				return true, nil
			}
		case <-pollCtx.Done():
			// Another poll is reading the inbox and may be reading our message too; the database says.
			return s.status(ctx, userID)
		}
	}
	defer func() { <-s.lock }()
	dl, _ := pollCtx.Deadline()
	if !waited || time.Until(dl) >= s.minRemaining {
		if err := s.drain(ctx, pollCtx, userID); err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, err
		}
	}
	return s.status(ctx, userID)
}

func (s *ZaloLinkService) status(ctx context.Context, userID string) (bool, error) {
	sctx, scancel := context.WithTimeout(ctx, s.statusBudget)
	defer scancel()
	linked, _, err := s.repo.GetLink(sctx, userID)
	return linked, err
}

// drain keeps a getUpdates waiting while pollCtx lives, and always finishes the messages it has
// read. The deadline only stops new getUpdates calls: a message Zalo already handed over is not
// handed over again. Each wait is cut to fit the budget left, so the deadline does not cut a
// call while Zalo may be handing a message over.
func (s *ZaloLinkService) drain(ctx, pollCtx context.Context, userID string) error {
	for seen := 0; seen < zaloPollMaxMsgs; {
		wait := s.waitFor(pollCtx)
		if wait < 1 {
			if seen > 0 {
				return nil // too little left for another wait
			}
			wait = 1 // a tiny budget (tests, tuning) still asks Zalo once, so silence is reported
		}
		ups, err := s.bot.GetUpdates(pollCtx, wait)
		switch {
		case errors.Is(err, domain.ErrZaloNoUpdates):
			return nil // Zalo waited the whole time and nothing came: the page asks again
		case err != nil && ctx.Err() != nil:
			return ctx.Err() // the caller left; not our deadline
		case err != nil && pollCtx.Err() != nil && seen == 0:
			// Zalo did not answer even once in the whole budget: that is a failure to report,
			// not "no new messages", or the admin would see "not linked" with no hint why.
			return &domain.ZaloAPIError{Err: domain.ErrZaloTimeout}
		case err != nil && pollCtx.Err() != nil:
			return nil // our own deadline after real work, not Zalo's failure
		case err != nil:
			return err
		case len(ups) == 0:
			return nil // "ok" with nothing in it: same as no more updates, and it must not spin
		}
		seen += len(ups)
		var first error
		for _, u := range ups {
			hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.handleBudget)
			if err := s.handle(hctx, u); err != nil && first == nil {
				first = err
			}
			cancel()
		}
		if first != nil {
			return first
		}
		// Someone else's message (another admin's code, or chatter) does not end the wait;
		// ours does, so the page hears at once.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.statusBudget)
		linked, _, err := s.repo.GetLink(sctx, userID)
		cancel()
		if err == nil && linked {
			return nil
		}
	}
	return nil
}

// waitFor is the getUpdates wait, in seconds, that fits in what is left of pollCtx.
func (s *ZaloLinkService) waitFor(pollCtx context.Context) int {
	dl, ok := pollCtx.Deadline()
	if !ok {
		return zaloPollWait
	}
	return min(zaloPollWait, int((time.Until(dl)-s.margin)/s.second))
}

func (s *ZaloLinkService) handle(ctx context.Context, u domain.ZaloUpdate) error {
	if u.ChatID == "" || strings.TrimSpace(u.Text) == "" {
		return nil
	}
	if s.muted(u.ChatID) {
		return nil
	}
	codes := zaloCodesIn(u.Text)
	if len(codes) == 0 {
		return nil // ordinary chat, not a try
	}
	good, tried := false, false
	for _, c := range codes {
		tried = tried || c.prefixed
		res, err := s.repo.Link(ctx, zaloHash(c.code), u.ChatID, u.SenderName, s.now())
		if err != nil {
			return fmt.Errorf("zalo link: %w", err)
		}
		switch res.Outcome {
		case domain.ZaloLinkedNow:
			good = true
			s.announceLinked()
			s.reply(ctx, u.ChatID, "Đã đăng ký nhận thông báo ELC cho tài khoản "+res.AccountName+". Muốn dừng, huỷ trong trang quản trị.")
			if res.ReplacedChatID != "" {
				s.reply(ctx, res.ReplacedChatID, "Tài khoản "+res.AccountName+" vừa chuyển nhận thông báo ELC sang một Zalo khác. Zalo này sẽ không nhận nữa.")
			}
		case domain.ZaloAlreadyLinked:
			good = true
		case domain.ZaloChatTaken:
			s.log.Warn("zalo link: this chat already belongs to another account, nothing moved", zap.String("chat", zalobot.Mask(u.ChatID)))
		}
	}
	// A bare 8-character word is tried against the codes, but only an "ELC-" try counts as a
	// wrong guess: an admin typing ordinary words must not lock themselves out.
	if !good && tried {
		s.countWrong(u.ChatID)
	}
	return nil
}

func (s *ZaloLinkService) linkedChan() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linkedCh
}

// announceLinked wakes every Poll waiting for the lock.
func (s *ZaloLinkService) announceLinked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.linkedCh)
	s.linkedCh = make(chan struct{})
}

// reply sends a notice. A failed one does not undo the link, and must not fail the poll.
func (s *ZaloLinkService) reply(ctx context.Context, chatID, text string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.replyBudget)
	defer cancel()
	if err := s.bot.SendMessage(rctx, chatID, text); err != nil {
		s.log.Warn("zalo link: could not send a notice", zap.String("chat", zalobot.Mask(chatID)), zap.Error(err))
	}
}

// Status says whether the user has a linked Zalo and the name Zalo showed for it.
func (s *ZaloLinkService) Status(ctx context.Context, userID string) (bool, string, error) {
	return s.repo.GetLink(ctx, userID)
}

// Unlink removes the user's link and any code still waiting.
// CancelCode drops the code the user is waiting on; an existing link is left alone.
func (s *ZaloLinkService) CancelCode(ctx context.Context, userID string) error {
	return s.repo.CancelCode(ctx, userID)
}

func (s *ZaloLinkService) Unlink(ctx context.Context, userID string) error {
	return s.repo.Unlink(ctx, userID)
}

func (s *ZaloLinkService) muted(chatID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.wrong[chatID]
	return w != nil && s.now().Before(w.until)
}

func (s *ZaloLinkService) countWrong(chatID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.wrong) > zaloMuteSweep {
		for k, w := range s.wrong {
			if now.After(w.reset) {
				delete(s.wrong, k)
			}
		}
	}
	w := s.wrong[chatID]
	if w == nil || now.After(w.reset) {
		w = &zaloWrong{}
		s.wrong[chatID] = w
	}
	w.count++
	w.reset = now.Add(zaloMuteFor)
	if w.count >= zaloMaxWrong {
		w.until = now.Add(zaloMuteFor)
		s.log.Warn("zalo link: too many wrong codes, ignoring this chat for an hour", zap.String("chat", zalobot.Mask(chatID)))
	}
}

type zaloCandidate struct {
	code     string // 8 upper-case Crockford characters
	prefixed bool   // the text said "ELC", so the sender meant a code
}

// zaloCodesIn finds the codes a message may hold. Crockford reads O as 0 and I or L as 1, so
// a code copied by eye still works.
func zaloCodesIn(text string) []zaloCandidate {
	var out []zaloCandidate
	for _, m := range zaloCodePattern.FindAllStringSubmatch(text, -1) {
		code := strings.NewReplacer("O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(m[2] + m[3]))
		if strings.Trim(code, zaloCodeAlphabet) != "" {
			continue
		}
		out = append(out, zaloCandidate{code: code, prefixed: m[1] != ""})
		if len(out) == zaloMaxGuess {
			break
		}
	}
	return out
}

func zaloHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
