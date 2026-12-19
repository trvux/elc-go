package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/auth/domain"
)

type PostgresZaloLinkRepository struct{ pool *pgxpool.Pool }

var _ domain.ZaloLinkRepository = (*PostgresZaloLinkRepository)(nil)

func NewPostgresZaloLinkRepository(pool *pgxpool.Pool) *PostgresZaloLinkRepository {
	return &PostgresZaloLinkRepository{pool: pool}
}

func (r *PostgresZaloLinkRepository) ReplaceCode(ctx context.Context, userID, codeHash string, expiresAt time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("zalo link repository replace code: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM zalo_link_codes WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("zalo link repository replace code: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO zalo_link_codes (code_hash, user_id, expires_at) VALUES ($1, $2, $3)`, codeHash, userID, expiresAt); err != nil {
		return fmt.Errorf("zalo link repository replace code: %w", err)
	}
	return tx.Commit(ctx)
}

func (r *PostgresZaloLinkRepository) Link(ctx context.Context, codeHash, chatID, displayName string, now time.Time) (domain.ZaloLinkResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}
	defer tx.Rollback(ctx)

	// FOR UPDATE OF c: two chats sending the same code at once take turns, so one code links once.
	var userID, account, role, status string
	var expiresAt time.Time
	var usedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT c.user_id, c.expires_at, c.used_at, COALESCE(NULLIF(u.name, ''), u.email), u.role::text, u.status::text
		FROM zalo_link_codes c JOIN users u ON u.id = c.user_id
		WHERE c.code_hash = $1
		FOR UPDATE OF c`, codeHash).Scan(&userID, &expiresAt, &usedAt, &account, &role, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ZaloLinkResult{}, nil
	}
	if err != nil {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}
	// Asked for a code as staff, then made a member or disabled: the code is not honoured, so the
	// person is not told "registered" for messages they will never get.
	if domain.UserStatus(status) != domain.UserStatusActive || !domain.CanReceiveLeadNotices(role) {
		return domain.ZaloLinkResult{}, nil
	}
	named := func(o domain.ZaloLinkOutcome) domain.ZaloLinkResult {
		return domain.ZaloLinkResult{Outcome: o, AccountName: account}
	}

	var owner string
	err = tx.QueryRow(ctx, `SELECT user_id FROM zalo_recipients WHERE chat_id = $1`, chatID).Scan(&owner)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}
	if usedAt != nil {
		if owner == userID { // same chat, same code: the message came twice
			return named(domain.ZaloAlreadyLinked), nil
		}
		return domain.ZaloLinkResult{}, nil
	}
	if !now.Before(expiresAt) {
		return domain.ZaloLinkResult{}, nil
	}
	if owner != "" && owner != userID {
		return named(domain.ZaloChatTaken), nil
	}

	var previous string
	err = tx.QueryRow(ctx, `SELECT chat_id FROM zalo_recipients WHERE user_id = $1`, userID).Scan(&previous)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO zalo_recipients (user_id, chat_id, display_name, linked_at) VALUES ($1, $2, NULLIF($3, ''), $4)
		ON CONFLICT (user_id) DO UPDATE SET chat_id = EXCLUDED.chat_id, display_name = EXCLUDED.display_name, linked_at = EXCLUDED.linked_at`,
		userID, chatID, displayName, now)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // the chat was linked to someone else a moment ago
		return named(domain.ZaloChatTaken), nil
	}
	if err != nil {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE zalo_link_codes SET used_at = $2 WHERE code_hash = $1`, codeHash, now); err != nil {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ZaloLinkResult{}, fmt.Errorf("zalo link repository link: %w", err)
	}
	res := named(domain.ZaloLinkedNow)
	if previous != chatID {
		res.ReplacedChatID = previous
	}
	return res, nil
}

func (r *PostgresZaloLinkRepository) GetLink(ctx context.Context, userID string) (bool, string, error) {
	var name *string
	err := r.pool.QueryRow(ctx, `SELECT display_name FROM zalo_recipients WHERE user_id = $1`, userID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("zalo link repository get link: %w", err)
	}
	if name == nil {
		return true, "", nil
	}
	return true, *name, nil
}

func (r *PostgresZaloLinkRepository) CancelCode(ctx context.Context, userID string) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM zalo_link_codes WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return fmt.Errorf("zalo link repository cancel code: %w", err)
	}
	return nil
}

func (r *PostgresZaloLinkRepository) Unlink(ctx context.Context, userID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("zalo link repository unlink: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM zalo_recipients WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("zalo link repository unlink: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM zalo_link_codes WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("zalo link repository unlink: %w", err)
	}
	return tx.Commit(ctx)
}

// ZaloRecipients is the chat ids that get system alerts now (domain.CanReceiveAlerts).
func (r *PostgresZaloLinkRepository) ZaloRecipients(ctx context.Context) ([]string, error) {
	return r.linkedChats(ctx, domain.CanReceiveAlerts)
}

// AlertEmails is the mailbox of every active account whose role passes domain.CanReceiveAlerts,
// lowercased, read at send time like the Zalo lists: an admin promoted in the app is mailed with
// no .env edit, and a demoted or disabled one stops with no row to clean up (#124).
func (r *PostgresZaloLinkRepository) AlertEmails(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT u.email, u.role::text, u.status::text FROM users u
		WHERE u.email IS NOT NULL AND u.email <> ''
		ORDER BY u.created_at, u.id`)
	if err != nil {
		return nil, fmt.Errorf("alert emails: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var email, role, status string
		if err := rows.Scan(&email, &role, &status); err != nil {
			return nil, fmt.Errorf("alert emails: %w", err)
		}
		if domain.UserStatus(status) == domain.UserStatusActive && domain.CanReceiveAlerts(role) {
			out = append(out, strings.ToLower(strings.TrimSpace(email)))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("alert emails: %w", err)
	}
	return out, nil
}

// ZaloLeadRecipients is the chat ids that are told about a new lead now
// (domain.CanReceiveLeadNotices).
func (r *PostgresZaloLinkRepository) ZaloLeadRecipients(ctx context.Context) ([]string, error) {
	return r.linkedChats(ctx, domain.CanReceiveLeadNotices)
}

// linkedChats is the linked accounts that are still active and whose role passes may. Role and
// status are read at send time, so a demoted or disabled account stops receiving with no row to
// clean up. Which roles count is decided in domain, not by this query.
func (r *PostgresZaloLinkRepository) linkedChats(ctx context.Context, may func(role string) bool) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT z.chat_id, u.role::text, u.status::text
		FROM zalo_recipients z JOIN users u ON u.id = z.user_id
		ORDER BY z.linked_at, z.user_id`)
	if err != nil {
		return nil, fmt.Errorf("zalo recipients: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var chat, role, status string
		if err := rows.Scan(&chat, &role, &status); err != nil {
			return nil, fmt.Errorf("zalo recipients: %w", err)
		}
		if domain.UserStatus(status) == domain.UserStatusActive && may(role) {
			ids = append(ids, chat)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("zalo recipients: %w", err)
	}
	return ids, nil
}

// LeadStaff is every active account that is told about leads, linked to Zalo or not.
func (r *PostgresZaloLinkRepository) LeadStaff(ctx context.Context) ([]domain.LeadStaff, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT COALESCE(NULLIF(u.name, ''), u.email), u.email, u.role::text, COALESCE(z.chat_id, '')
		FROM users u LEFT JOIN zalo_recipients z ON z.user_id = u.id
		WHERE u.status = $1
		ORDER BY u.created_at, u.id`, string(domain.UserStatusActive))
	if err != nil {
		return nil, fmt.Errorf("lead staff: %w", err)
	}
	defer rows.Close()
	var out []domain.LeadStaff
	for rows.Next() {
		var s domain.LeadStaff
		var role string
		if err := rows.Scan(&s.Name, &s.Email, &role, &s.ChatID); err != nil {
			return nil, fmt.Errorf("lead staff: %w", err)
		}
		if domain.CanReceiveLeadNotices(role) {
			s.Admin = domain.CanReceiveAlerts(role)
			out = append(out, s)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("lead staff: %w", err)
	}
	return out, nil
}

// Identity is the caller's own mailbox (lowercased) and the Zalo chat they linked, empty when none.
// Used only to mark "you" on the alert recipients page.
func (r *PostgresZaloLinkRepository) Identity(ctx context.Context, userID string) (email, chatID string, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT lower(coalesce(u.email, '')), coalesce(z.chat_id, '')
		FROM users u LEFT JOIN zalo_recipients z ON z.user_id = u.id
		WHERE u.id = $1`, userID).Scan(&email, &chatID)
	if err != nil {
		return "", "", fmt.Errorf("zalo link identity: %w", err)
	}
	return strings.TrimSpace(email), chatID, nil
}
