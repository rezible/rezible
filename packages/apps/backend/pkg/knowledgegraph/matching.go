package knowledgegraph

import (
	"fmt"
	"slices"
	"strings"
)

// NormalizeString lower-cases the value, replaces every run of characters outside [a-z0-9] with `-`
// and trims `-`.
func NormalizeString(value string) string {
	var b strings.Builder
	separated := false
	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			separated = false
		} else if !separated {
			b.WriteByte('-')
			separated = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// GenericServiceNameTerms are the terms a team may add to a service's name without naming a different
// process. Terms such as `worker`, `web` or `app` name a different process of the same product, so they are
// not here.
var GenericServiceNameTerms = []string{"api", "svc", "service", "server", "backend"}

// ServiceNameStem returns the normalized name with one generic term removed from its end or, failing that,
// its start, as a whole `-`-separated token. A name that is only a generic term has an empty stem.
func ServiceNameStem(name string) string {
	stem, _ := splitGenericServiceNameTerm(NormalizeString(name))
	return stem
}

func splitGenericServiceNameTerm(normalized string) (string, string) {
	for _, term := range GenericServiceNameTerms {
		if normalized == term {
			return "", term
		}
	}
	for _, term := range GenericServiceNameTerms {
		if stem, found := strings.CutSuffix(normalized, "-"+term); found {
			return stem, term
		}
	}
	for _, term := range GenericServiceNameTerms {
		if stem, found := strings.CutPrefix(normalized, term+"-"); found {
			return stem, term
		}
	}
	return normalized, ""
}

// SimilarServiceNames reports whether two service names differ, once normalized, only by a generic term, and
// says which terms, for example "`checkout` and `checkout-api` differ only by the generic term `api`".
func SimilarServiceNames(a, b string) (string, bool) {
	names := []string{NormalizeString(a), NormalizeString(b)}
	slices.Sort(names)
	if names[0] == names[1] {
		return "", false
	}
	stemA, termA := splitGenericServiceNameTerm(names[0])
	stemB, termB := splitGenericServiceNameTerm(names[1])
	if stemA == "" || stemA != stemB {
		return "", false
	}

	terms := make([]string, 0, 2)
	for _, term := range []string{termA, termB} {
		if term != "" && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	differ := fmt.Sprintf("the generic term `%s`", terms[0])
	if len(terms) == 2 {
		differ = fmt.Sprintf("the generic terms `%s` and `%s`", terms[0], terms[1])
	}
	return fmt.Sprintf("`%s` and `%s` differ only by %s", names[0], names[1], differ), true
}
