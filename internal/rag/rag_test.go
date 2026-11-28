package rag

import (
	"math"
	"testing"
)

func TestCosineSimilarity(t *testing.T) {
	a := []float64{1, 0, 0}
	b := []float64{1, 0, 0}
	if got := cosineSimilarity(a, b); math.Abs(got-1.0) > 1e-9 {
		t.Fatalf("expected 1.0, got %v", got)
	}

	c := []float64{0, 1, 0}
	if got := cosineSimilarity(a, c); math.Abs(got-0.0) > 1e-9 {
		t.Fatalf("expected 0.0, got %v", got)
	}

	if got := cosineSimilarity(nil, b); got != -1 {
		t.Fatalf("expected -1 for empty vector, got %v", got)
	}
}
