package values

import (
	"math"
	"slices"
	"testing"
)

func TestNormalization(t *testing.T) {
	input := SplitList(" water, ,food, water ")
	if !slices.Equal(input, []string{"water", "food", "water"}) || !slices.Equal(UniqueValues(input...), []string{"water", "food"}) {
		t.Fatal(input)
	}
	if TitleCase("first_aid-kit") != "First Aid Kit" || NormalizeToken(" FOOD ") != "food" {
		t.Fatal("invalid labels")
	}
	for _, tc := range []struct{ input, want float64 }{{-1, 0}, {0.5, 0.5}, {2, 1}, {math.NaN(), 0.1}, {math.Inf(1), 0.1}} {
		if got := ClampConfidence(tc.input, 0.1); got != tc.want {
			t.Errorf("%v got %v", tc.input, got)
		}
	}
}
