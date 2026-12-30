package cliupdate

import (
	"errors"
	"strings"
	"testing"
)

func TestVerifierDiagnostics(t *testing.T) {
	for _, tc := range []struct{ last, want string }{
		{"cannot download stacksmith-linux-amd64.sigstore.json", "Check the approved tag"},
		{"cannot download NOTICE.sigstore.json", "Check the approved tag"},
		{"cannot confirm signature for install.sh", "Stop and check approval"},
		{"cannot download installXsh", "trusted Bash"},
		{"download timed out for SHA256SUMS", "download timed out"},
		{"cannot confirm signature for stacksmith-linux-arm64", "Stop and check approval"},
		{"signature check timed out for SHA256SUMS", "Sigstore access"},
		{"unexpected file list or checksum mismatch", "report the discrepancy privately"},
		{"cannot download temporary Cosign", "Check HTTPS access"},
		{"temporary Cosign checksum mismatch", "report the discrepancy privately"},
		{"cannot download private-data", "trusted Bash"},
		{"cannot download stacksmith-linux-amd64\nprivate-data", "trusted Bash"},
	} {
		stderr := "\x1b[31mhttps://example.invalid/private-data\nVerification failed: " + tc.last + "\n"
		err := verificationFailure("v1.0.0", []byte(stderr))
		if !errors.Is(err, ErrVerification) || !strings.Contains(err.Error(), tc.want) ||
			strings.Contains(err.Error(), "private-data") || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("unexpected verification advice: %v", err)
		}
	}
}
