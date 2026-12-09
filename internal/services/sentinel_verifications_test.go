package services

import "testing"

func TestSentinelVerificationOutcome(t *testing.T) {
	cases := []struct {
		name       string
		status     string
		openCrit   int
		observed   int64
		target     int64
		want       string
	}{
		{"generation reached", "Adopted", 0, 24, 24, "SUCCESS"},
		{"operational no generation", "Adopted", 0, 3, 0, "SUCCESS"},
		{"still pending generation", "Adopted", 0, 23, 24, "NEUTRAL"},
		{"open critical incident", "Adopted", 1, 24, 24, "REGRESSION"},
		{"device not adopted", "Offline", 0, 24, 24, "REGRESSION"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sentinelVerificationOutcome(tc.status, tc.openCrit, tc.observed, tc.target, nil); got != tc.want {
				t.Fatalf("outcome = %s, want %s", got, tc.want)
			}
		})
	}
}
