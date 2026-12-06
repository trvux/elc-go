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

	"github.com/trvux/elc-go/internal/auth/domain"
	"github.com/trvux/elc-go/internal/platform/zalobot"
)

const (
	zaloCodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // Crockford base32: no I, L, O, U
	zaloCodeLen      = 8                                  // 8 x 5 bits = 40 bits
	zaloCodeTTL      = 10 * time.Minute

	zaloPollBudget  = 15 * time.Second // total time one Poll may take, lock wait included
	zaloPollWait    = 3                // seconds each getUpdates waits
	zaloPollMaxMsgs = 20

	zaloMaxWrong  = 5
	zaloMuteFor   = time.Hour
	zaloMaxGuess  = 5 // codes read from one message
	zaloMuteSweep = 1000
)

// A code is 4 + 4 characters, maybe split by a space or dash, maybe after "ELC".
var zaloCodePattern = regexp.MustCompile(`(?i)(?:\belc[\s-]*|\b)([0-9a-z]{4})[\s-]?([0-9a-z]{4})\b`)

// ZaloLinkService lets an admin link their Zalo to the alert bot with a one-time code.
// Nothing here listens: the admin presses a button, the server reads the bot's inbox once.
type ZaloLinkService struct {
	bot  domain.ZaloBot
	repo domain.ZaloLinkRepository
	log  *zap.Logger
	now  func() time.Time

	budget time.Duration
	// lock keeps two polls from reading the bot's inbox at once (a message read by one is gone
	// for the other). A channel, not a sync.Mutex, so waiting for it can give up with the budget.
	lock chan struct{}

	mu    sync.Mutex
	wrong map[string]*zaloWrong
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
		budget: zaloPollBudget,
		lock:   make(chan struct{}, 1),
		wrong:  map[string]*zaloWrong{},
	}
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

// Poll reads what people sent the bot, links every chat that sent a good code (to whichever
// admin the code belongs to, not just userID), and answers whether userID is linked, read from
// the database. It is bounded: it stops on "no more updates", after 15 seconds, or after 20
// messages.
func (s *ZaloLinkService) Poll(ctx context.Context, userID string) (bool, error) {
	pollCtx, cancel := context.WithTimeout(ctx, s.budget)
	defer cancel()

	select {
	case s.lock <- struct{}{}:
		defer func() { <-s.lock }()
		if err := s.drain(pollCtx); err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, err
		}
	case <-pollCtx.Done():
		// Another poll is reading the inbox and may be reading our message too; the database says.
	}
	linked, _, err := s.repo.GetLink(ctx, userID)
	return linked, err
}

func (s *ZaloLinkService) drain(ctx context.Context) error {
	for seen := 0; seen < zaloPollMaxMsgs; {
		ups, err := s.bot.GetUpdates(ctx, zaloPollWait)
		switch {
		case errors.Is(err, domain.ErrZaloNoUpdates):
			return nil
		case err != nil && ctx.Err() != nil:
			return nil // our own deadline, not Zalo's failure
		case err != nil:
			return err
		}
		for _, u := range ups {
			seen++
			if err := s.handle(ctx, u); err != nil {
				return err
			}
		}
	}
	return nil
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
	good := false
	for _, code := range codes {
		res, err := s.repo.Link(ctx, zaloHash(code), u.ChatID, u.SenderName, s.now())
		if err != nil {
			return fmt.Errorf("zalo link: %w", err)
		}
		switch res.Outcome {
		case domain.ZaloLinkedNow:
			good = true
			// A failed reply does not undo the link, and must not fail the poll.
			if err := s.bot.SendMessage(ctx, u.ChatID, "Đã đăng ký nhận cảnh báo ELC cho tài khoản "+res.AccountName+". Muốn dừng, huỷ trong trang quản trị."); err != nil {
				s.log.Warn("zalo link: could not send the confirmation", zap.String("chat", zalobot.Mask(u.ChatID)), zap.Error(err))
			}
		case domain.ZaloAlreadyLinked:
			good = true
		case domain.ZaloChatTaken:
			s.log.Warn("zalo link: this chat already belongs to another account, nothing moved", zap.String("chat", zalobot.Mask(u.ChatID)))
		}
	}
	if !good {
		s.countWrong(u.ChatID)
	}
	return nil
}

// Status says whether the user has a linked Zalo and the name Zalo showed for it.
func (s *ZaloLinkService) Status(ctx context.Context, userID string) (bool, string, error) {
	return s.repo.GetLink(ctx, userID)
}

// Unlink removes the user's link and any code still waiting.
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

// zaloCodesIn finds the codes a message may hold, as 8 upper-case Crockford characters.
// Crockford reads O as 0 and I or L as 1, so a code copied by eye still works.
func zaloCodesIn(text string) []string {
	var out []string
	for _, m := range zaloCodePattern.FindAllStringSubmatch(text, -1) {
		code := strings.NewReplacer("O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(m[1] + m[2]))
		if strings.Trim(code, zaloCodeAlphabet) != "" {
			continue
		}
		out = append(out, code)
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
