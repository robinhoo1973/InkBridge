//go:build e2e

package main

import "testing"

func TestServiceScenarios(t *testing.T) {
	for name, run := range scenarios {
		want := "PASS"
		if name == "upload" {
			want = "BLOCKED"
		}
		t.Run(name, func(t *testing.T) {
			got := run()
			if got.Status != want {
				t.Fatalf("status = %s, want %s (%s)", got.Status, want, got.Reason)
			}
			if want == "PASS" && got.Actual == "" {
				t.Fatal("PASS has no actual observation")
			}
		})
	}
}
