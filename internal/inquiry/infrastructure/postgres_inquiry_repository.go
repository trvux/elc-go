package infrastructure

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/u-huey/elc-go/internal/inquiry/domain"
)

// PostgresInquiryRepository implements domain.InquiryRepository against the
// inquiries table.
type PostgresInquiryRepository struct {
	pool *pgxpool.Pool
}

var _ domain.InquiryRepository = (*PostgresInquiryRepository)(nil)

func NewPostgresInquiryRepository(pool *pgxpool.Pool) *PostgresInquiryRepository {
	return &PostgresInquiryRepository{pool: pool}
}

const inquiryColumns = `id, name, phone, email, message, product_id, project_id, service_id,
	lead_type, sub_type, qualify_data, attachments,
	channel, gclid, utm_source, utm_medium, utm_campaign, utm_term, utm_content, ga_client_id, session_id,
	status, internal_note, conversion_value, ads_conversion_synced_at,
	source_ip, user_agent, created_at, updated_at`

func (r *PostgresInquiryRepository) Create(ctx context.Context, inquiry *domain.Inquiry) (*domain.Inquiry, error) {
	// One statement, so a form lead is never saved without its place in the notification queue
	// (elc-go#55). A contact click has no name or phone yet and is not announced.
	query := `
		WITH created AS (
			INSERT INTO inquiries (
				name, phone, email, message, product_id, project_id, service_id,
				lead_type, sub_type, qualify_data, attachments,
				channel, gclid, utm_source, utm_medium, utm_campaign, utm_term, utm_content, ga_client_id, session_id,
				status, source_ip, user_agent
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)
			RETURNING ` + inquiryColumns + `
		), queued AS (
			INSERT INTO inquiry_notifications (inquiry_id) SELECT id FROM created WHERE channel = 'form'
		)
		SELECT ` + inquiryColumns + ` FROM created`

	// attachments is a domain []Attachment — marshaled to JSON here so pgx sends
	// it as a jsonb value rather than encoding a Go slice as a postgres
	// array; qualifyData is already json.RawMessage (raw bytes), same as
	// how internal/page's Content field is inserted as-is. A nil slice
	// marshals to JSON `null`, not `[]` — normalize so the stored value
	// matches the column's `[]` default instead of a JSON null.
	attachments := inquiry.Attachments()
	if attachments == nil {
		attachments = []domain.Attachment{}
	}
	attachmentsBytes, err := json.Marshal(attachments)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository create: marshal attachments: %w", err)
	}
	// Cast to json.RawMessage, not plain []byte — pgx's default type map
	// sends plain []byte through the bytea codec (wrong wire format for a
	// jsonb column: "invalid input syntax for type json"), but recognizes
	// json.RawMessage specifically and sends it as JSON text, same as
	// qualifyData below.
	attachmentsJSON := json.RawMessage(attachmentsBytes)

	row := r.pool.QueryRow(ctx, query,
		inquiry.Name(), inquiry.Phone(), inquiry.Email(), inquiry.Message(),
		inquiry.ProductID(), inquiry.ProjectID(), inquiry.ServiceID(),
		string(inquiry.LeadType()), inquiry.SubType(), inquiry.QualifyData(), attachmentsJSON,
		string(inquiry.Channel()), inquiry.GCLID(), inquiry.UTMSource(), inquiry.UTMMedium(),
		inquiry.UTMCampaign(), inquiry.UTMTerm(), inquiry.UTMContent(), inquiry.GAClientID(), inquiry.SessionID(),
		string(inquiry.Status()), inquiry.SourceIP(), inquiry.UserAgent(),
	)
	created, err := scanInquiry(row)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository create: %w", err)
	}
	return created, nil
}

func (r *PostgresInquiryRepository) GetAll(ctx context.Context, filter domain.InquiryFilter) ([]*domain.Inquiry, error) {
	query := "SELECT " + inquiryColumns + " FROM inquiries"
	conditions, args := inquiryFilterConditions(filter)
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY created_at DESC"

	argN := len(args) + 1
	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT $%d", argN)
		args = append(args, filter.Limit)
		argN++
	}
	if filter.Offset > 0 {
		query += fmt.Sprintf(" OFFSET $%d", argN)
		args = append(args, filter.Offset)
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository getAll: %w", err)
	}
	defer rows.Close()

	var inquiries []*domain.Inquiry
	for rows.Next() {
		inquiry, err := scanInquiry(rows)
		if err != nil {
			return nil, fmt.Errorf("inquiry repository getAll scan: %w", err)
		}
		inquiries = append(inquiries, inquiry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inquiry repository getAll rows: %w", err)
	}

	return inquiries, nil
}

func (r *PostgresInquiryRepository) Count(ctx context.Context, filter domain.InquiryFilter) (int, error) {
	query := "SELECT COUNT(*) FROM inquiries"
	conditions, args := inquiryFilterConditions(filter)
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}

	var count int
	if err := r.pool.QueryRow(ctx, query, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("inquiry repository count: %w", err)
	}
	return count, nil
}

func (r *PostgresInquiryRepository) GetByID(ctx context.Context, id string) (*domain.Inquiry, error) {
	query := "SELECT " + inquiryColumns + " FROM inquiries WHERE id = $1"

	row := r.pool.QueryRow(ctx, query, id)
	inquiry, err := scanInquiry(row)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("inquiry repository getById: %w", err)
	}
	return inquiry, nil
}

func (r *PostgresInquiryRepository) Update(ctx context.Context, inquiry *domain.Inquiry) (*domain.Inquiry, error) {
	query := `
		UPDATE inquiries
		SET status = $1, internal_note = $2, updated_at = now()
		WHERE id = $3
		RETURNING ` + inquiryColumns

	row := r.pool.QueryRow(ctx, query, string(inquiry.Status()), inquiry.InternalNote(), inquiry.ID())
	updated, err := scanInquiry(row)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository update: %w", err)
	}
	return updated, nil
}

func (r *PostgresInquiryRepository) FindOpenBySessionAndChannel(ctx context.Context, sessionID string, channel domain.ContactChannel) (*domain.Inquiry, error) {
	query := `
		SELECT ` + inquiryColumns + `
		FROM inquiries
		WHERE session_id = $1 AND channel = $2 AND status IN ('new', 'contacted')
		ORDER BY created_at DESC
		LIMIT 1`

	row := r.pool.QueryRow(ctx, query, sessionID, string(channel))
	inquiry, err := scanInquiry(row)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("inquiry repository findOpenBySessionAndChannel: %w", err)
	}
	return inquiry, nil
}

func (r *PostgresInquiryRepository) UpdateClickContext(ctx context.Context, inquiry *domain.Inquiry) (*domain.Inquiry, error) {
	query := `
		UPDATE inquiries
		SET lead_type = $1, sub_type = $2, product_id = $3, project_id = $4, service_id = $5,
			qualify_data = $6,
			gclid = $7, utm_source = $8, utm_medium = $9, utm_campaign = $10, utm_term = $11, utm_content = $12, ga_client_id = $13,
			updated_at = now()
		WHERE id = $14
		RETURNING ` + inquiryColumns

	row := r.pool.QueryRow(ctx, query,
		string(inquiry.LeadType()), inquiry.SubType(), inquiry.ProductID(), inquiry.ProjectID(), inquiry.ServiceID(),
		inquiry.QualifyData(),
		inquiry.GCLID(), inquiry.UTMSource(), inquiry.UTMMedium(), inquiry.UTMCampaign(), inquiry.UTMTerm(), inquiry.UTMContent(), inquiry.GAClientID(),
		inquiry.ID(),
	)
	updated, err := scanInquiry(row)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository updateClickContext: %w", err)
	}
	return updated, nil
}

func (r *PostgresInquiryRepository) UpdateDetails(ctx context.Context, inquiry *domain.Inquiry) (*domain.Inquiry, error) {
	query := `
		UPDATE inquiries
		SET name = $1, phone = $2, conversion_value = $3, updated_at = now()
		WHERE id = $4
		RETURNING ` + inquiryColumns

	row := r.pool.QueryRow(ctx, query, inquiry.Name(), inquiry.Phone(), inquiry.ConversionValue(), inquiry.ID())
	updated, err := scanInquiry(row)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository updateDetails: %w", err)
	}
	return updated, nil
}

func (r *PostgresInquiryRepository) UpdateAdsConversionSync(ctx context.Context, inquiry *domain.Inquiry) (*domain.Inquiry, error) {
	query := `
		UPDATE inquiries
		SET ads_conversion_synced_at = $1, updated_at = now()
		WHERE id = $2
		RETURNING ` + inquiryColumns

	row := r.pool.QueryRow(ctx, query, inquiry.AdsConversionSyncedAt(), inquiry.ID())
	updated, err := scanInquiry(row)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository updateAdsConversionSync: %w", err)
	}
	return updated, nil
}

func (r *PostgresInquiryRepository) FindPendingAdsConversionSync(ctx context.Context) ([]*domain.Inquiry, error) {
	query := `
		SELECT ` + inquiryColumns + `
		FROM inquiries
		WHERE status = 'converted' AND ads_conversion_synced_at IS NULL AND ga_client_id IS NOT NULL
		ORDER BY created_at`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("inquiry repository findPendingAdsConversionSync: %w", err)
	}
	defer rows.Close()

	var inquiries []*domain.Inquiry
	for rows.Next() {
		inquiry, err := scanInquiry(rows)
		if err != nil {
			return nil, fmt.Errorf("inquiry repository findPendingAdsConversionSync scan: %w", err)
		}
		inquiries = append(inquiries, inquiry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inquiry repository findPendingAdsConversionSync rows: %w", err)
	}

	return inquiries, nil
}

// inquiryFilterConditions builds WHERE clauses shared by GetAll/Count so the
// two queries can never drift out of sync with each other.
func inquiryFilterConditions(filter domain.InquiryFilter) ([]string, []any) {
	conditions := []string{}
	args := []any{}
	argN := 1

	if filter.Status != "" && filter.Status != "all" {
		conditions = append(conditions, fmt.Sprintf("status = $%d", argN))
		args = append(args, filter.Status)
		argN++
	}
	if filter.Search != "" {
		conditions = append(conditions, fmt.Sprintf("(name ILIKE $%d OR phone ILIKE $%d OR email ILIKE $%d)", argN, argN, argN))
		args = append(args, "%"+filter.Search+"%")
		argN++
	}
	if !filter.From.IsZero() {
		conditions = append(conditions, fmt.Sprintf("created_at >= $%d", argN))
		args = append(args, filter.From)
		argN++
	}
	if !filter.To.IsZero() {
		conditions = append(conditions, fmt.Sprintf("created_at < $%d", argN))
		args = append(args, filter.To)
		argN++
	}
	if len(filter.IDs) > 0 {
		conditions = append(conditions, fmt.Sprintf("id = ANY($%d::uuid[])", argN))
		args = append(args, filter.IDs)
		argN++
	}

	return conditions, args
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanInquiry(row rowScanner) (*domain.Inquiry, error) {
	var (
		id, name, phone, status, leadType, channel string
		email, message                             *string
		productID                                  *string
		projectID                                  *string
		serviceID                                  *string
		subType                                    *string
		qualifyData                                json.RawMessage
		attachmentsRaw                             json.RawMessage
		gclid, utmSource, utmMedium                *string
		utmCampaign, utmTerm, utmContent           *string
		gaClientID                                 *string
		sessionID                                  *string
		internalNote                               *string
		conversionValue                            *float64
		adsConversionSyncedAt                      *time.Time
		sourceIP                                   *string
		userAgent                                  *string
		createdAt, updatedAt                       time.Time
	)

	if err := row.Scan(
		&id, &name, &phone, &email, &message,
		&productID, &projectID, &serviceID,
		&leadType, &subType, &qualifyData, &attachmentsRaw,
		&channel, &gclid, &utmSource, &utmMedium, &utmCampaign, &utmTerm, &utmContent, &gaClientID, &sessionID,
		&status, &internalNote, &conversionValue, &adsConversionSyncedAt,
		&sourceIP, &userAgent,
		&createdAt, &updatedAt,
	); err != nil {
		return nil, err
	}

	var attachments []domain.Attachment
	if len(attachmentsRaw) > 0 {
		if err := json.Unmarshal(attachmentsRaw, &attachments); err != nil {
			return nil, fmt.Errorf("inquiry repository scan: unmarshal attachments: %w", err)
		}
	}

	return domain.RehydrateInquiry(
		id, name, phone, email, message,
		productID, projectID, serviceID,
		domain.LeadType(leadType), subType, qualifyData, attachments,
		domain.ContactChannel(channel),
		gclid, utmSource, utmMedium, utmCampaign, utmTerm, utmContent, gaClientID, sessionID,
		domain.InquiryStatus(status), internalNote,
		conversionValue, adsConversionSyncedAt,
		sourceIP, userAgent,
		createdAt, updatedAt,
	), nil
}
