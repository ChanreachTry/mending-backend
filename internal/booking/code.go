package booking

import (
	"crypto/rand"
	"fmt"
	"time"
)

const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func generateCode(prefix string) (string, error) {
	randomBytes := make([]byte, 8)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", fmt.Errorf("generate code: %w", err)
	}

	suffix := make([]byte, len(randomBytes))
	for i, b := range randomBytes {
		suffix[i] = codeAlphabet[int(b)%len(codeAlphabet)]
	}

	return fmt.Sprintf("%s-%s-%s", prefix, time.Now().UTC().Format("20060102"), suffix), nil
}
