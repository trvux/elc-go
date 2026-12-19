package infrastructure

import (
	"context"
	"fmt"
	"time"

	"github.com/u-huey/elc-go/internal/inquiry/domain"
)

var _ domain.NotificationStore = (*PostgresInquiryRepository)(nil)

func (r *PostgresInquiryRepository) Due(ctx context.Context, now time.Time, limit int) ([]*domain.Notification, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT i.id, i.name, i.phone, i.email, i.message, i.lead_type,
			coalesce(p.name, pr.title, s.title, ''),
			i.qualify_data, jsonb_array_length(i.attachments), i.created_at,
			n.attempts, n.delivered_to
		FROM inquiry_notifications n
		JOIN inquiries i ON i.id = n.inquiry_id
		LEFT JOIN products p ON p.id = i.product_id
		LEFT JOIN projects pr ON pr.id = i.project_id
		LEFT JOIN services s ON s.id = i.service_id
		WHERE n.sent_at IS NULL AND n.failed_at IS NULL AND n.next_attempt_at <= $1
		ORDER BY i.created_at
		LIMIT $2`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("notification queue: %w", err)
	}
	defer rows.Close()

	var out []*domain.Notification
	for rows.Next() {
		var n domain.Notification
		var leadType string
		if err := rows.Scan(&n.InquiryID, &n.Name, &n.Phone, &n.Email, &n.Message, &leadType,
			&n.Interest, &n.QualifyData, &n.Attachments, &n.CreatedAt, &n.Attempts, &n.Delivered); err != nil {
			return nil, fmt.Errorf("notification queue scan: %w", err)
		}
		n.LeadType = domain.LeadType(leadType)
		out = append(out, &n)
	}
	return out, rows.Err()
}

func (r *PostgresInquiryRepository) Retry(ctx context.Context, n *domain.Notification, next time.Time, reason string) error {
	return r.record(ctx, n, `next_attempt_at = $4, last_error = $5`, next, reason)
}

func (r *PostgresInquiryRepository) Sent(ctx context.Context, n *domain.Notification, now time.Time) error {
	return r.record(ctx, n, `sent_at = $4, last_error = NULL`, now)
}

func (r *PostgresInquiryRepository) GiveUp(ctx context.Context, n *domain.Notification, now time.Time, reason string) error {
	return r.record(ctx, n, `failed_at = $4, last_error = $5`, now, reason)
}

func (r *PostgresInquiryRepository) record(ctx context.Context, n *domain.Notification, set string, extra ...any) error {
	delivered := n.Delivered
	if delivered == nil {
		delivered = []string{} // the column is NOT NULL
	}
	args := append([]any{n.InquiryID, n.Attempts, delivered}, extra...)
	if _, err := r.pool.Exec(ctx, `UPDATE inquiry_notifications SET attempts = $2, delivered_to = $3, `+set+` WHERE inquiry_id = $1`, args...); err != nil {
		return fmt.Errorf("notification record: %w", err)
	}
	return nil
}
