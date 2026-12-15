// Package pathsearch implements the pure path matching and ranking used by
// both the local GUI index and the server-side manifest search.
package pathsearch

import (
	"path"
	"sort"
	"strings"
)

var accentFold = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ä", "a", "ã", "a", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ò", "o", "ó", "o", "ô", "o", "ö", "o", "õ", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ç", "c", "ñ", "n",
)

// Fold lowercases and folds accents, so "perche" finds "Perché".
func Fold(text string) string {
	return accentFold.Replace(strings.ToLower(text))
}

// Normalize splits a query into folded, non-empty terms.
func Normalize(query string) []string {
	return strings.Fields(Fold(query))
}

// Score matches a slash-separated relative path against every folded term.
// Exact basename +10, basename prefix +6, basename contains +4, path contains
// +1. It returns false as soon as one term is absent.
func Score(relPath string, terms []string) (int, bool) {
	if len(terms) == 0 {
		return 0, false
	}
	full := Fold(relPath)
	name := path.Base(full)
	score := 0
	for _, term := range terms {
		switch {
		case strings.HasPrefix(name, term):
			score += 6
		case strings.Contains(name, term):
			score += 4
		case strings.Contains(full, term):
			score++
		default:
			return 0, false
		}
	}
	if name == strings.Join(terms, " ") {
		score += 10
	}
	return score, true
}

// Candidate is one item to be matched by Rank.
type Candidate[T any] struct {
	Item  T
	Path  string
	MTime int64
}

// Match is a Candidate that matched the query.
type Match[T any] struct {
	Item  T
	Path  string
	MTime int64
	Score int
}

// Rank filters candidates matching all query terms and orders them by score
// desc, mtime desc, path asc, then applies limit when positive.
func Rank[T any](candidates []Candidate[T], query string, limit int) []Match[T] {
	terms := Normalize(query)
	if len(terms) == 0 {
		return nil
	}
	hits := make([]Match[T], 0, 64)
	for _, candidate := range candidates {
		score, ok := Score(candidate.Path, terms)
		if !ok {
			continue
		}
		hits = append(hits, Match[T]{
			Item:  candidate.Item,
			Path:  candidate.Path,
			MTime: candidate.MTime,
			Score: score,
		})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].MTime != hits[j].MTime {
			return hits[i].MTime > hits[j].MTime
		}
		return hits[i].Path < hits[j].Path
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
