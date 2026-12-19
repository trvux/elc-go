package infrastructure

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/u-huey/elc-go/internal/product/domain"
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

	args := []any{}
	// The description query is built from the cleaned words, not the raw query
	// (websearch reads a dash as "not"): all words, either size of "a|b".
	textual := make([]string, len(words))
	for i, w := range words {
		either := []string{}
		for _, part := range strings.Split(w, "|") {
			args = append(args, part)
			either = append(either, fmt.Sprintf("websearch_to_tsquery('simple', immutable_unaccent($%d))", len(args)))
		}
		textual[i] = "(" + strings.Join(either, " || ") + ")"
	}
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
  AND search_vector @@ (%s)`,
		productJoin, strings.Join(scope, " AND "), strings.Join(conds, " AND "), strings.Join(textual, " && ")), args...)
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
	andAHalf     = regexp.MustCompile(`(?i)(^|[^\d.])(\d+)hp *(?:rưỡi|ruoi)`)
	spacedUnit   = regexp.MustCompile(`(?i)(\d) +(hp|btu)\b`)
	measure      = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)(hp|btu)?$`)
)

// btu matches "12000btu", "12.000 BTU/h", "12 000 btu"; btuRange also
// "9000-12000 btu" and "9000 btu đến 18000 btu".
const (
	btuNumber = `(\d{1,3})[., ]?(\d{3})`
	btuUnit   = ` *btu(?: */ *hr?)?\b`
)

var (
	btu      = regexp.MustCompile(`(?i)\b` + btuNumber + btuUnit)
	btuRange = regexp.MustCompile(`(?i)\b` + btuNumber + `(?: *btu)? *(?:-|–|đến|den|tới|toi) *` + btuNumber + btuUnit)
)

// btuSizes maps cooling capacity to the horsepower in product names: each entry
// covers the BTU/h above the previous one. Boundaries follow Daikin's FY26
// dealer pricelist and the catalog; where two sizes share a capacity, both.
var btuSizes = []struct {
	upTo int
	hp   string
}{
	{10000, "1hp"}, {14000, "1.5hp"}, {19000, "2hp"}, {23000, "2.5hp"}, {25000, "2.5hp|3hp"},
	{28000, "3hp"}, {32000, "3.5hp"}, {38000, "4hp"}, {44000, "4.5hp|5hp"}, {50000, "5hp|5.5hp"},
}

// sizeAt is the index in btuSizes of a capacity, false outside household sizes.
func sizeAt(thousands, rest string) (int, bool) {
	n, _ := strconv.Atoi(thousands + rest)
	if n < 7000 {
		return 0, false
	}
	for i, size := range btuSizes {
		if n <= size.upTo {
			return i, true
		}
	}
	return 0, false
}

// btuToHP leaves anything outside household sizes as typed.
func btuToHP(match string) string {
	m := btu.FindStringSubmatch(match)
	if i, ok := sizeAt(m[1], m[2]); ok {
		return btuSizes[i].hp
	}
	return m[1] + m[2] + "btu"
}

// btuRangeToHP gives every size from one end to the other, as "a|b|c".
func btuRangeToHP(match string) string {
	m := btuRange.FindStringSubmatch(match)
	from, okFrom := sizeAt(m[1], m[2])
	to, okTo := sizeAt(m[3], m[4])
	if !okFrom || !okTo {
		return match
	}
	sizes := []string{}
	for _, size := range btuSizes[min(from, to) : max(from, to)+1] {
		for _, hp := range strings.Split(size.hp, "|") {
			if !slices.Contains(sizes, hp) {
				sizes = append(sizes, hp)
			}
		}
	}
	return strings.Join(sizes, "|")
}

// searchWords splits a query, reading "1,5 HP" and "1,5 ngựa" as the single word "1.5HP".
func searchWords(query string) []string {
	query = btuRange.ReplaceAllStringFunc(query, btuRangeToHP)
	query = btu.ReplaceAllStringFunc(query, btuToHP)
	query = horsepower.ReplaceAllString(decimalComma.ReplaceAllString(query, "$1.$2"), "${1}hp")
	query = spacedUnit.ReplaceAllString(query, "$1$2")
	query = andAHalf.ReplaceAllString(query, "${1}${2}.5hp")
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
	// "2.5hp|3hp", from a BTU figure or range: any of these sizes.
	notSize := func(s string) bool { return !measure.MatchString(s) }
	if parts := strings.Split(w, "|"); len(parts) > 1 && !slices.ContainsFunc(parts, notSize) {
		conds := make([]string, len(parts))
		for i, part := range parts {
			conds[i], args = searchWordCondition(part, n+i, args) // a size binds one argument
		}
		return "(" + strings.Join(conds, " OR ") + ")", args
	}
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

// SearchPublishedIDs is the public search box: IDs of published products whose
// name, model code, category or brand has every word of text. Same matching as
// the product list, so the header and the catalog agree.
func SearchPublishedIDs(ctx context.Context, q searchQuerier, text string) ([]string, error) {
	published := domain.ProductStatusPublished
	f, err := resolveSearch(ctx, q, domain.ProductFilter{Search: text, Status: &published})
	if err != nil {
		return nil, err
	}
	return f.SearchIDs, nil
}
