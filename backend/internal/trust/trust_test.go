package trust

import "testing"

func TestReportThresholds(t *testing.T) {
	for _, tc := range []struct {
		score float64
		count int
		want  Status
	}{
		{0.8, 0, StatusAutoAccepted}, {0.799, 1, StatusPending}, {0.4, 2, StatusConfirmed},
		{0.399, 3, StatusPending}, {0.399, 4, StatusConfirmed},
	} {
		if got := EvaluateTaskStatus(tc.score, tc.count); got != tc.want {
			t.Errorf("trust %v confirmations %d got %s want %s", tc.score, tc.count, got, tc.want)
		}
	}
}
