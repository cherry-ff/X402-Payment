package gateway

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

const headerRecoveryKey = "X-X402-Recovery-Key"

func computeRecoveryKey(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}

func recoveryKeyMatches(expected, provided string) bool {
	if strings.TrimSpace(expected) == "" {
		return true
	}
	left := []byte(strings.TrimSpace(expected))
	right := []byte(strings.TrimSpace(provided))
	if len(left) == 0 || len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare(left, right) == 1
}
