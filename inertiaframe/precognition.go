package inertiaframe

import (
	"strings"
	"unicode/utf8"
)

// Each wildcard matches one or more characters within a single field segment.
func matchesPrecognitionField(field, pattern string) bool {
	if !strings.Contains(pattern, "*") {
		return field == pattern
	}

	for {
		segment, remainingField, moreField := strings.Cut(field, ".")
		part, remainingPattern, morePattern := strings.Cut(pattern, ".")

		if moreField != morePattern || !matchesPrecognitionSegment(segment, part) {
			return false
		}

		if !morePattern {
			return true
		}

		field, pattern = remainingField, remainingPattern
	}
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

	lastWildcard := strings.LastIndexByte(remainder, '*')

	field, ok = strings.CutSuffix(field, remainder[lastWildcard+1:])
	if !ok {
		return false
	}

	// Take the earliest match for each interior literal, leaving as much
	// room as possible for the remaining wildcards.
	if lastWildcard >= 0 {
		for literal := range strings.SplitSeq(remainder[:lastWildcard], "*") {
			_, size := utf8.DecodeRuneInString(field)
			if size == 0 {
				return false
			}

			_, field, ok = strings.Cut(field[size:], literal)
			if !ok {
				return false
			}
		}
	}

	return field != ""
}
