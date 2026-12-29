package cmd

import "testing"

func TestMPVPathOverride(t *testing.T) {
	t.Setenv("NEOVIOLET_MPV", "environment")
	if got := mpvOverride(false, ""); got != "environment" {
		t.Fatal(got)
	}
	if got := mpvOverride(true, "custom path"); got != "custom path" {
		t.Fatal(got)
	}
	if got := mpvOverride(true, ""); got != "" {
		t.Fatal("explicit empty argument did not clear the environment override")
	}
}
