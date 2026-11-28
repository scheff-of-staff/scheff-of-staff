package main

import (
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

// embedDim matches text-embedding-3-small, the model the vault index
// is built for (the Qdrant collection is created with this size).
const embedDim = 1536

// embed is a bag-of-words vector: each word is hashed to a dimension
// and a sign, and the result is scaled to unit length. Texts that share
// words score closer, so the demo's semantic search finds real (if
// purely lexical) matches. It is deterministic: same text, same vector.
func embed(text string) []float64 {
	v := make([]float64, embedDim)
	for _, w := range words(text) {
		h := fnv.New64a()
		h.Write([]byte(w))
		sum := h.Sum64()
		sign := 1.0
		if sum&1 == 1 {
			sign = -1
		}
		v[(sum>>1)%embedDim] += sign
	}
	var norm float64
	for _, x := range v {
		norm += x * x
	}
	if norm == 0 {
		v[0] = 1 // a text with no words still gets a valid unit vector
		return v
	}
	norm = math.Sqrt(norm)
	for i := range v {
		v[i] /= norm
	}
	return v
}

// words lowercases text and splits it on anything that isn't a letter
// or digit, dropping one-letter words.
func words(text string) []string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if len([]rune(f)) > 1 {
			out = append(out, f)
		}
	}
	return out
}
