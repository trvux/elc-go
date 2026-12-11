package domain

import (
	"context"
	"errors"
	"time"
)

// ErrZaloNoUpdates is what ZaloBot.GetUpdates returns when the wait ended with nothing new
// (Zalo's 408). It ends a poll; it is not a failure.
var ErrZaloNoUpdates = errors.New("zalo: no new updates")

// ZaloUpdate is one message someone sent to the bot.
type ZaloUpdate struct {
	ChatID     string
	SenderName string
	Text       string
}

// ZaloBot is the part of the Zalo Bot API the link flow needs.
type ZaloBot interface {
	GetUpdates(ctx context.Context, timeoutSec int) ([]ZaloUpdate, error)
	SendMessage(ctx context.Context, chatID, text string) error
}

// ZaloLinkOutcome says what became of one code a chat sent.
type ZaloLinkOutcome int

const (
	// ZaloNoMatch: the code is unknown, expired, or already used by someone else.
	ZaloNoMatch ZaloLinkOutcome = iota
	// ZaloLinkedNow: the code was good and this chat is now the admin's recipient.
	ZaloLinkedNow
	// ZaloAlreadyLinked: the same chat used the same code before (an update delivered twice).
	ZaloAlreadyLinked
	// ZaloChatTaken: the code was good but the chat already belongs to another account. Nothing moved.
	ZaloChatTaken
)

type ZaloLinkResult struct {
	Outcome ZaloLinkOutcome
	// AccountName is the admin account the code belongs to; set unless Outcome is ZaloNoMatch.
	AccountName string
	// ReplacedChatID is the chat this admin had before, when ZaloLinkedNow moved them to a new one.
	ReplacedChatID string
}

// ZaloLinkRepository keeps one-time codes (only their hashes) and the chat each admin linked.
type ZaloLinkRepository interface {
	// ReplaceCode drops the user's earlier codes and stores this one.
	ReplaceCode(ctx context.Context, userID, codeHash string, expiresAt time.Time) error
	// Link spends the code for chatID, all in one transaction. Matching is idempotent.
	Link(ctx context.Context, codeHash, chatID, displayName string, now time.Time) (ZaloLinkResult, error)
	// GetLink reports whether the user has a linked chat, and the name Zalo showed for it.
	GetLink(ctx context.Context, userID string) (linked bool, displayName string, err error)
	// CancelCode drops the user's codes that are still waiting. The link and spent codes stay
	// (a spent code is how a repeated delivery of the same message is told apart).
	CancelCode(ctx context.Context, userID string) error
	// Unlink removes the user's link and any code still waiting.
	Unlink(ctx context.Context, userID string) error
}

// ErrZaloTimeout is a Zalo that did not answer within the time given.
var ErrZaloTimeout = errors.New("Zalo phản hồi quá chậm, thử lại sau")

// ZaloAPIError is a failure on the Zalo side (quota, bad token, network). It is its own type so
// the HTTP layer can tell the admin "Zalo is the problem" and show its message, which never
// holds the bot token, without ever showing database errors the same way.
type ZaloAPIError struct{ Err error }

func (e *ZaloAPIError) Error() string { return e.Err.Error() }
func (e *ZaloAPIError) Unwrap() error { return e.Err }
