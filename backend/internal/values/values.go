// Package values provides shared normalization and identifier helpers.
package values

import (
	"crypto/rand"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CreateID preserves the existing prefix_UUID format and generates a v4 UUID.
func CreateID(prefix string) string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s_%x-%x-%x-%x-%x", prefix, id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// NormalizeList trims items and drops empty ones while preserving their order.
func NormalizeList(items []string) []string {
	normalized := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			normalized = append(normalized, item)
		}
	}
	return normalized
}

// SplitList normalizes a comma-separated input from a form or import.
func SplitList(value string) []string {
	return NormalizeList(strings.Split(value, ","))
}

func TitleCase(value string) string {
	words := strings.FieldsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || r == '_' || r == '-'
	})
	for i, word := range words {
		first, size := utf8.DecodeRuneInString(word)
		words[i] = string(unicode.ToUpper(first)) + strings.ToLower(word[size:])
	}
	return strings.Join(words, " ")
}

func NormalizeToken(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func ClampConfidence(value, fallback float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fallback
	}
	return min(1, max(0, value))
}

// UniqueValues returns the first occurrence of each nonempty trimmed value.
func UniqueValues(items ...string) []string {
	unique := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		unique = append(unique, item)
	}
	return unique
}
