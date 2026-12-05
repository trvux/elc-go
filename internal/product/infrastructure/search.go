package infrastructure

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/trvux/elc-go/internal/product/domain"
)

// searchText is what a search word is matched against.
const searchText = "s.doc"

type searchQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// resolveSearch sets filter.SearchIDs: products having every word in name, model
// code, category or brand. The description (000018) mentions other machine
// types, so it only counts when that finds nothing.
func resolveSearch(ctx context.Context, q searchQuerier, filter domain.ProductFilter) (domain.ProductFilter, error) {
	if strings.TrimSpace(filter.Search) == "" {
		return filter, nil
	}
	words := searchWords(filter.Search)
	if len(words) == 0 {
		filter.SearchIDs = []string{}
		return filter, nil
	}

	// The cleaned words, not the raw query: websearch reads a dash as "not".
	args := []any{strings.Join(words, " ")}
	conds := make([]string, len(words))
	for i, w := range words {
		conds[i], args = searchWordCondition(w, len(args)+1, args)
	}
	scope := []string{"TRUE"}
	if !filter.IncludeDeleted {
		scope = append(scope, "p.deleted_at IS NULL")
	}
	if filter.Status != nil {
		args = append(args, *filter.Status)
		scope = append(scope, fmt.Sprintf("p.status = $%d", len(args)))
	}

	rows, err := q.Query(ctx, fmt.Sprintf(`
WITH s AS MATERIALIZED (
    SELECT p.id, p.search_vector,
        immutable_unaccent(concat_ws(' ', p.name, p.variant_mpns, c.name, br.name)) AS doc
    %s WHERE %s
),
strict AS (SELECT id FROM s WHERE %s)
SELECT id::text FROM strict
UNION ALL
SELECT id::text FROM s
WHERE NOT EXISTS (SELECT 1 FROM strict)
  AND search_vector @@ websearch_to_tsquery('simple', immutable_unaccent($1))`,
		productJoin, strings.Join(scope, " AND "), strings.Join(conds, " AND ")), args...)
	if err != nil {
		return filter, fmt.Errorf("product repository search: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return filter, fmt.Errorf("product repository search rows: %w", err)
	}
	filter.SearchIDs = append([]string{}, ids...) // empty, not nil: nothing matched
	return filter, nil
}

// minRunesForTypo: trigram scoring of shorter words matches unrelated ones
// ("treo" scores against "trần", "LG" against anything).
const minRunesForTypo = 5

var (
	decimalComma = regexp.MustCompile(`(\d),(\d)`)
	horsepower   = regexp.MustCompile(`(?i)(\d) *(?:ngựa|ngua)`) // spoken "hp"
	andAHalf     = regexp.MustCompile(`(?i)(\d+)hp *(?:rưỡi|ruoi)`)
	spacedUnit   = regexp.MustCompile(`(?i)(\d) +(hp|btu)\b`)
	measure      = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)(hp|btu)?$`)
)

// searchWords splits a query, reading "1,5 HP" and "1,5 ngựa" as the single word "1.5HP".
func searchWords(query string) []string {
	query = horsepower.ReplaceAllString(decimalComma.ReplaceAllString(query, "$1.$2"), "${1}hp")
	query = spacedUnit.ReplaceAllString(query, "$1$2")
	query = andAHalf.ReplaceAllString(query, "${1}.5hp")
	words := []string{}
	for _, w := range strings.Fields(query) {
		notWord := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) }
		// A mark alone (an emoji's variation selector) is not a word.
		hasText := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
		if w = strings.TrimFunc(w, notWord); strings.IndexFunc(w, hasText) >= 0 {
			words = append(words, w)
		}
	}
	return words
}

// searchWordCondition requires word w, bound as $n, to be in searchText.
func searchWordCondition(w string, n int, args []any) (string, []any) {
	if m := measure.FindStringSubmatch(w); m != nil {
		// The whole number: 1.5hp is not 11.5hp, 2 is not 2.5.
		pattern := `(^|[^0-9.])` + regexp.QuoteMeta(m[1])
		if m[2] != "" {
			pattern += " ?" + m[2]
		} else {
			pattern += `($|[^0-9.])`
		}
		return fmt.Sprintf("%s ~* $%d", searchText, n), append(args, pattern)
	}

	args = append(args, w)
	// Escaped after unaccent, which turns some characters into regex syntax.
	literal := fmt.Sprintf(`regexp_replace(immutable_unaccent($%d), '([^[:alnum:][:space:]])', '\\\1', 'g')`, n)
	// Model codes may be typed from the middle; words must start a word.
	if strings.IndexFunc(w, unicode.IsDigit) >= 0 {
		return fmt.Sprintf("%s ~* %s", searchText, literal), args
	}
	cond := fmt.Sprintf(`%s ~* ('\m' || %s)`, searchText, literal)
	if len([]rune(w)) >= minRunesForTypo {
		cond = fmt.Sprintf("(%s OR word_similarity(immutable_unaccent($%d), %s) > 0.3)", cond, n, searchText)
	}
	return cond, args
}
