package inertiaframe

import (
	"strings"
	"unicode/utf8"
)

// Each wildcard matches one or more characters within a single field segment.
func matchesPrecognitionField(field, pattern string) bool {
	// Validators report literal dots without the selector's escape character.
	pattern = strings.ReplaceAll(pattern, `\.`, ".")
	if !strings.Contains(pattern, "*") {
		return field == pattern
	}

	hasSegment := true
	for part := range strings.SplitSeq(pattern, ".") {
		if !hasSegment {
			return false
		}

		var segment string

		segment, field, hasSegment = strings.Cut(field, ".")

		if !matchesPrecognitionSegment(segment, part) {
			return false
		}
	}

	return !hasSegment
}

func matchesPrecognitionSegment(field, pattern string) bool {
	prefix, remainder, wildcard := strings.Cut(pattern, "*")
	if !wildcard {
		return field == pattern
	}

	field, ok := strings.CutPrefix(field, prefix)
	if !ok {
		return false
	}

	for field != "" {
		literal, rest, moreWildcards := strings.Cut(remainder, "*")
		if !moreWildcards {
			return len(field) > len(literal) && strings.HasSuffix(field, literal)
		}

		// Consume one rune for the wildcard, then take the earliest match
		// for the next literal to leave room for subsequent wildcards.
		_, size := utf8.DecodeRuneInString(field)

		_, field, ok = strings.Cut(field[size:], literal)
		if !ok {
			return false
		}

		remainder = rest
	}

	return false
}
