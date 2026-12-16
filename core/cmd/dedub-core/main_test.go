package main

import "testing"

func TestResolveDiagnosticsFlagMatchesBuildConfig(t *testing.T) {
	if resolveDiagnosticsFlag(false) {
		t.Fatalf("resolveDiagnosticsFlag(false) = true, want false")
	}
	if got := resolveDiagnosticsFlag(true); got != experimentalDiagnosticsBuild {
		t.Fatalf("resolveDiagnosticsFlag(true) = %v, want experimentalDiagnosticsBuild (%v)", got, experimentalDiagnosticsBuild)
	}
}
